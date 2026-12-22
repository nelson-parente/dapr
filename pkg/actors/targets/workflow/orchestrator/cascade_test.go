/*
Copyright 2026 The Dapr Authors
Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at
    http://www.apache.org/licenses/LICENSE-2.0
Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package orchestrator

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/wrapperspb"

	actorapi "github.com/dapr/dapr/pkg/actors/api"
	remindersfake "github.com/dapr/dapr/pkg/actors/reminders/fake"
	routerfake "github.com/dapr/dapr/pkg/actors/router/fake"
	"github.com/dapr/dapr/pkg/actors/targets/workflow/common"
	internalsv1pb "github.com/dapr/dapr/pkg/proto/internals/v1"
	wfenginestate "github.com/dapr/dapr/pkg/runtime/wfengine/state"
	"github.com/dapr/dapr/pkg/runtime/wfengine/todo"
	"github.com/dapr/durabletask-go/api/protos"
	"github.com/dapr/durabletask-go/backend"
)

type delivery struct {
	reminders []*actorapi.CreateReminderRequest
	calls     []*internalsv1pb.InternalInvokeRequest
	// failed reminds the fakes to fail deliveries to these instances. The
	// error is permanent, so the create is not retried.
	failed map[string]error
}

func (d *delivery) orchestrator(t *testing.T) *orchestrator {
	t.Helper()
	return &orchestrator{
		factory: &factory{
			appID:            "testapp",
			actorType:        "dapr.internal.default.testapp.workflow",
			actorTypeBuilder: common.NewActorTypeBuilder("default"),
			reminders: remindersfake.New().WithCreate(func(_ context.Context, req *actorapi.CreateReminderRequest) error {
				d.reminders = append(d.reminders, req)
				return d.failed[req.ActorID]
			}),
			router: routerfake.New().WithCallFn(func(ctx context.Context, req *internalsv1pb.InternalInvokeRequest) (*internalsv1pb.InternalInvokeResponse, error) {
				_, bounded := ctx.Deadline()
				assert.True(t, bounded, "the call runs under the parent's lock and must be bounded")
				d.calls = append(d.calls, req)
				return nil, d.failed[req.GetActor().GetActorId()]
			}),
		},
		actorID: "parent",
	}
}

func terminatedEvent(recurse bool) *protos.HistoryEvent {
	return &protos.HistoryEvent{EventType: &protos.HistoryEvent_ExecutionTerminated{
		ExecutionTerminated: &protos.ExecutionTerminatedEvent{Input: wrapperspb.String("why"), Recurse: recurse},
	}}
}

func Test_terminateChildren(t *testing.T) {
	t.Parallel()

	children := []*backend.HistoryEvent{
		hostedChildEvent("local", "localwf", ""),
		hostedChildEvent("remote", "remotewf", "otherapp"),
		hostedChildEvent("last", "", ""),
	}

	t.Run("no cascade without a recursive terminate", func(t *testing.T) {
		t.Parallel()
		d := new(delivery)
		o := d.orchestrator(t)
		require.NoError(t, o.terminateChildren(t.Context(), &wfenginestate.State{History: children}))
		require.NoError(t, o.terminateChildren(t.Context(), &wfenginestate.State{
			History: append([]*backend.HistoryEvent{terminatedEvent(false)}, children...),
		}))
		assert.Empty(t, d.reminders)
		assert.Empty(t, d.calls)
	})

	state := &wfenginestate.State{History: append([]*backend.HistoryEvent{terminatedEvent(true)}, children...)}

	t.Run("every child gets the event on the app which hosts it", func(t *testing.T) {
		t.Parallel()
		d := new(delivery)
		require.NoError(t, d.orchestrator(t).terminateChildren(t.Context(), state))

		require.Len(t, d.reminders, 2)
		for i, id := range []string{"local", "last"} {
			r := d.reminders[i]
			assert.Equal(t, id, r.ActorID)
			assert.Equal(t, "dapr.internal.default.testapp.workflow", r.ActorType)
			assert.Equal(t, reminderCascadeTerminate, r.Name)
			var event backend.HistoryEvent
			require.NoError(t, r.Data.UnmarshalTo(&event))
			assert.Equal(t, "why", event.GetExecutionTerminated().GetInput().GetValue())
			assert.True(t, event.GetExecutionTerminated().GetRecurse(), "grandchildren must be terminated too")
		}
		require.NotNil(t, d.reminders[0].ConcurrencyKey)
		assert.Equal(t, "localwf", *d.reminders[0].ConcurrencyKey)
		assert.Nil(t, d.reminders[1].ConcurrencyKey, "a child with no name has no per-name limit")

		require.Len(t, d.calls, 1)
		call := d.calls[0]
		assert.Equal(t, todo.AddWorkflowEventMethod, call.GetMessage().GetMethod())
		assert.Equal(t, "dapr.internal.default.otherapp.workflow", call.GetActor().GetActorType())
		assert.Equal(t, "remote", call.GetActor().GetActorId())
		assert.Equal(t, []string{"parent"}, call.GetMetadata()[todo.MetadataSenderInstanceID].GetValues())
		assert.Equal(t, []string{"testapp"}, call.GetMetadata()[todo.MetadataSenderAppID].GetValues())
		var event backend.HistoryEvent
		require.NoError(t, proto.Unmarshal(call.GetMessage().GetData().GetValue(), &event))
		assert.True(t, event.GetExecutionTerminated().GetRecurse())
	})

	t.Run("a failed delivery does not stop the others", func(t *testing.T) {
		t.Parallel()
		localErr := status.Error(codes.PermissionDenied, "denied")
		remoteErr := errors.New("unreachable")
		d := &delivery{failed: map[string]error{"local": localErr, "remote": remoteErr}}

		// Both errors are returned, so the caller retries the cascade.
		err := d.orchestrator(t).terminateChildren(t.Context(), state)
		require.ErrorIs(t, err, localErr)
		require.ErrorIs(t, err, remoteErr)
		require.ErrorContains(t, err, `child "local"`)
		require.ErrorContains(t, err, `child "remote"`)

		require.Len(t, d.calls, 1)
		require.Len(t, d.reminders, 2)
		assert.Equal(t, "last", d.reminders[1].ActorID)
	})
}

// The reminder is the only thing which tells the workflow that a task could
// not be dispatched: lost, the workflow waits for the task forever.
func Test_failTaskViaReminder(t *testing.T) {
	t.Parallel()

	failed := func() *protos.HistoryEvent {
		return &protos.HistoryEvent{EventType: &protos.HistoryEvent_TaskFailed{
			TaskFailed: &protos.TaskFailedEvent{TaskScheduledId: 4},
		}}
	}

	t.Run("the failure is stamped as authored by this app", func(t *testing.T) {
		t.Parallel()
		d := new(delivery)
		o := d.orchestrator(t)
		require.NoError(t, o.failTaskViaReminder(t.Context(), failed()))
		require.NoError(t, o.failTaskViaReminder(t.Context(), failed()))

		require.Len(t, d.reminders, 2)
		assert.NotEqual(t, d.reminders[0].Name, d.reminders[1].Name, "one failure must not replace another")
		for _, r := range d.reminders {
			assert.Equal(t, "dapr.internal.default.testapp.workflow", r.ActorType)
			assert.Equal(t, "parent", r.ActorID)
			assert.Contains(t, r.Name, common.ReminderPrefixActivityResult)
			require.NotNil(t, r.Overwrite)
			assert.False(t, *r.Overwrite)

			var event protos.HistoryEvent
			require.NoError(t, r.Data.UnmarshalTo(&event))
			assert.Equal(t, int32(-1), event.GetEventId())
			assert.Equal(t, "testapp", event.GetRouter().GetSourceAppID())
			assert.NotNil(t, event.GetTimestamp())
			assert.Equal(t, int32(4), event.GetTaskFailed().GetTaskScheduledId())
		}
	})

	t.Run("a reminder which exists already is a success", func(t *testing.T) {
		t.Parallel()
		d := &delivery{failed: map[string]error{"parent": status.Error(codes.AlreadyExists, "exists")}}
		require.NoError(t, d.orchestrator(t).failTaskViaReminder(t.Context(), failed()))
		assert.Len(t, d.reminders, 1)
	})

	t.Run("a permanent error is returned", func(t *testing.T) {
		t.Parallel()
		createErr := status.Error(codes.ResourceExhausted, "database space exceeded")
		d := &delivery{failed: map[string]error{"parent": createErr}}
		require.ErrorIs(t, d.orchestrator(t).failTaskViaReminder(t.Context(), failed()), createErr)
		assert.Len(t, d.reminders, 1)
	})
}
