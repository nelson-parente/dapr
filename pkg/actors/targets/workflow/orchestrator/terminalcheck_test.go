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
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/wrapperspb"

	routerfake "github.com/dapr/dapr/pkg/actors/router/fake"
	"github.com/dapr/dapr/pkg/actors/targets/workflow/common"
	commonv1pb "github.com/dapr/dapr/pkg/proto/common/v1"
	internalsv1pb "github.com/dapr/dapr/pkg/proto/internals/v1"
	wfenginestate "github.com/dapr/dapr/pkg/runtime/wfengine/state"
	"github.com/dapr/dapr/pkg/runtime/wfengine/todo"
	"github.com/dapr/durabletask-go/api"
	"github.com/dapr/durabletask-go/api/protos"
	"github.com/dapr/durabletask-go/backend"
)

type streamHandler = func(*internalsv1pb.InternalInvokeResponse) (bool, error)

func newTerminalCheckOrchestrator(callStream func(context.Context, *internalsv1pb.InternalInvokeRequest, streamHandler) error) *orchestrator {
	return &orchestrator{
		factory: &factory{
			appID:            "testapp",
			actorType:        "dapr.internal.default.testapp.workflow",
			actorTypeBuilder: common.NewActorTypeBuilder("default"),
			router:           routerfake.New().WithCallStreamFn(callStream),
		},
		actorID: "parent",
	}
}

func hostedChildEvent(instanceID, name, targetAppID string) *protos.HistoryEvent {
	e := &protos.HistoryEvent{
		EventType: &protos.HistoryEvent_ChildWorkflowInstanceCreated{
			ChildWorkflowInstanceCreated: &protos.ChildWorkflowInstanceCreatedEvent{InstanceId: instanceID, Name: name},
		},
	}
	if targetAppID != "" {
		e.Router = &protos.TaskRouter{SourceAppID: "testapp", TargetAppID: &targetAppID}
	}
	return e
}

func statusResponse(t *testing.T, code int32, msg proto.Message) *internalsv1pb.InternalInvokeResponse {
	t.Helper()
	resp := &internalsv1pb.InternalInvokeResponse{Status: &internalsv1pb.Status{Code: code}}
	if msg != nil {
		data, err := anypb.New(msg)
		require.NoError(t, err)
		resp.Message = &commonv1pb.InvokeResponse{Data: data}
	}
	return resp
}

// The check gates reuse of an instance ID: a child wrongly read as terminal
// lets a new run start while the old child still runs.
func Test_childTerminalCheck(t *testing.T) {
	t.Parallel()

	meta := func(s protos.OrchestrationStatus) *backend.WorkflowMetadata {
		return &backend.WorkflowMetadata{RuntimeStatus: s}
	}

	tests := map[string]struct {
		resp   *internalsv1pb.InternalInvokeResponse
		expErr error
		expMsg string
	}{
		"purged child": {
			resp:   statusResponse(t, http.StatusNotFound, nil),
			expErr: api.ErrInstanceNotFound,
		},
		"non-terminal subtree with a report": {
			resp:   statusResponse(t, http.StatusConflict, wrapperspb.String("child workflow 'x': "+api.ErrNotCompleted.Error())),
			expMsg: "child workflow 'x': " + api.ErrNotCompleted.Error(),
		},
		"non-terminal subtree without a report": {
			resp:   statusResponse(t, http.StatusConflict, nil),
			expErr: api.ErrNotCompleted,
		},
		"non-terminal subtree with an empty report": {
			resp:   statusResponse(t, http.StatusConflict, wrapperspb.String("")),
			expErr: api.ErrNotCompleted,
		},
		"running child": {
			resp:   statusResponse(t, http.StatusOK, meta(protos.OrchestrationStatus_ORCHESTRATION_STATUS_RUNNING)),
			expErr: api.ErrNotCompleted,
		},
		"completed child": {
			resp: statusResponse(t, http.StatusOK, meta(protos.OrchestrationStatus_ORCHESTRATION_STATUS_COMPLETED)),
		},
		"terminated child": {
			resp: statusResponse(t, http.StatusOK, meta(protos.OrchestrationStatus_ORCHESTRATION_STATUS_TERMINATED)),
		},
		"stream which ends without a response": {
			expErr: api.ErrNotCompleted,
		},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			o := newTerminalCheckOrchestrator(func(ctx context.Context, req *internalsv1pb.InternalInvokeRequest, stream streamHandler) error {
				_, bounded := ctx.Deadline()
				assert.True(t, bounded, "the check runs under the parent's lock and must be bounded")
				assert.Equal(t, todo.WaitForRuntimeStatus, req.GetMessage().GetMethod())
				assert.Equal(t, "child", req.GetActor().GetActorId())
				assert.Equal(t, []string{"true"}, req.GetMetadata()[todo.MetadataCheckSubtreeTerminal].GetValues())
				if test.resp == nil {
					return nil
				}
				done, err := stream(test.resp)
				assert.True(t, done, "the first response must end the stream")
				return err
			})

			err := o.childTerminalCheck(t.Context(), "wf", "child")
			switch {
			case test.expErr != nil:
				require.ErrorIs(t, err, test.expErr)
			case test.expMsg != "":
				require.EqualError(t, err, test.expMsg)
			default:
				require.NoError(t, err)
			}
		})
	}

	t.Run("call error", func(t *testing.T) {
		t.Parallel()
		callErr := errors.New("unreachable")
		o := newTerminalCheckOrchestrator(func(context.Context, *internalsv1pb.InternalInvokeRequest, streamHandler) error {
			return callErr
		})
		require.ErrorIs(t, o.childTerminalCheck(t.Context(), "wf", "child"), callErr)
	})

	t.Run("response which is not workflow metadata", func(t *testing.T) {
		t.Parallel()
		o := newTerminalCheckOrchestrator(func(_ context.Context, _ *internalsv1pb.InternalInvokeRequest, stream streamHandler) error {
			_, err := stream(statusResponse(t, http.StatusOK, wrapperspb.String("bad")))
			return err
		})
		require.Error(t, o.childTerminalCheck(t.Context(), "wf", "child"))
	})
}

func Test_childrenTerminalCheck(t *testing.T) {
	t.Parallel()

	state := &wfenginestate.State{History: []*backend.HistoryEvent{
		hostedChildEvent("purged", "a", ""),
		hostedChildEvent("remote", "b", "otherapp"),
		hostedChildEvent("last", "c", ""),
	}}

	t.Run("every child is checked on the app which hosts it", func(t *testing.T) {
		t.Parallel()

		got := make(map[string]string)
		o := newTerminalCheckOrchestrator(func(_ context.Context, req *internalsv1pb.InternalInvokeRequest, stream streamHandler) error {
			id := req.GetActor().GetActorId()
			got[id] = req.GetActor().GetActorType()
			resp := statusResponse(t, http.StatusOK, &backend.WorkflowMetadata{
				RuntimeStatus: protos.OrchestrationStatus_ORCHESTRATION_STATUS_COMPLETED,
			})
			if id == "purged" {
				resp = statusResponse(t, http.StatusNotFound, nil)
			}
			_, err := stream(resp)
			return err
		})

		require.NoError(t, o.childrenTerminalCheck(t.Context(), state))
		assert.Equal(t, map[string]string{
			"purged": "dapr.internal.default.testapp.workflow",
			"remote": "dapr.internal.default.otherapp.workflow",
			"last":   "dapr.internal.default.testapp.workflow",
		}, got)
	})

	t.Run("a running descendant is reported with its path", func(t *testing.T) {
		t.Parallel()

		o := newTerminalCheckOrchestrator(func(_ context.Context, req *internalsv1pb.InternalInvokeRequest, stream streamHandler) error {
			if req.GetActor().GetActorId() == "purged" {
				_, err := stream(statusResponse(t, http.StatusNotFound, nil))
				return err
			}
			_, err := stream(statusResponse(t, http.StatusConflict,
				wrapperspb.String("child workflow 'deep': "+api.ErrNotCompleted.Error())))
			return err
		})

		// The next level up matches on the suffix.
		require.EqualError(t, o.childrenTerminalCheck(t.Context(), state),
			"child workflow 'remote': child workflow 'deep': "+api.ErrNotCompleted.Error())
	})

	t.Run("a child which cannot be reached fails the check", func(t *testing.T) {
		t.Parallel()

		callErr := errors.New("unreachable")
		o := newTerminalCheckOrchestrator(func(context.Context, *internalsv1pb.InternalInvokeRequest, streamHandler) error {
			return callErr
		})
		err := o.childrenTerminalCheck(t.Context(), state)
		require.ErrorIs(t, err, callErr)
		require.ErrorContains(t, err, "failed to verify child workflow 'purged'")
	})
}

func Test_subtreeTerminalResponse(t *testing.T) {
	t.Parallel()

	running := func(_ context.Context, _ *internalsv1pb.InternalInvokeRequest, stream streamHandler) error {
		_, err := stream(statusResponse(t, http.StatusOK, &backend.WorkflowMetadata{
			RuntimeStatus: protos.OrchestrationStatus_ORCHESTRATION_STATUS_RUNNING,
		}))
		return err
	}
	state := &wfenginestate.State{History: []*backend.HistoryEvent{hostedChildEvent("kid", "a", "")}}
	completed := &backend.WorkflowMetadata{RuntimeStatus: protos.OrchestrationStatus_ORCHESTRATION_STATUS_COMPLETED}

	t.Run("purged instance", func(t *testing.T) {
		t.Parallel()
		resp, err := newTerminalCheckOrchestrator(running).subtreeTerminalResponse(t.Context(), state, nil)
		require.NoError(t, err)
		assert.Equal(t, int32(http.StatusNotFound), resp.GetStatus().GetCode())
	})

	t.Run("running instance gets the regular reply", func(t *testing.T) {
		t.Parallel()
		resp, err := newTerminalCheckOrchestrator(running).subtreeTerminalResponse(t.Context(), state,
			&backend.WorkflowMetadata{RuntimeStatus: protos.OrchestrationStatus_ORCHESTRATION_STATUS_RUNNING})
		require.NoError(t, err)
		assert.Nil(t, resp)
	})

	t.Run("completed instance without children gets the regular reply", func(t *testing.T) {
		t.Parallel()
		resp, err := newTerminalCheckOrchestrator(running).subtreeTerminalResponse(t.Context(), new(wfenginestate.State), completed)
		require.NoError(t, err)
		assert.Nil(t, resp)
	})

	t.Run("the caller decodes the report of a running child", func(t *testing.T) {
		t.Parallel()
		resp, err := newTerminalCheckOrchestrator(running).subtreeTerminalResponse(t.Context(), state, completed)
		require.NoError(t, err)
		require.Equal(t, int32(http.StatusConflict), resp.GetStatus().GetCode())

		caller := newTerminalCheckOrchestrator(func(_ context.Context, _ *internalsv1pb.InternalInvokeRequest, stream streamHandler) error {
			_, serr := stream(resp)
			return serr
		})
		require.EqualError(t, caller.childTerminalCheck(t.Context(), "wf", "parent"),
			"child workflow 'kid': "+api.ErrNotCompleted.Error())
	})
}
