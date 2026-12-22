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

package retentioner

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/wrapperspb"

	actorapi "github.com/dapr/dapr/pkg/actors/api"
	routerfake "github.com/dapr/dapr/pkg/actors/router/fake"
	targeterrors "github.com/dapr/dapr/pkg/actors/targets/errors"
	internalsv1pb "github.com/dapr/dapr/pkg/proto/internals/v1"
	"github.com/dapr/dapr/pkg/runtime/wfengine/todo"
	"github.com/dapr/durabletask-go/api"
)

func invoke(t *testing.T, data proto.Message, callErr error) (*internalsv1pb.InternalInvokeRequest, error) {
	t.Helper()

	var got *internalsv1pb.InternalInvokeRequest
	f := &factory{
		wfActorType: "workflow",
		actorType:   "retentioner",
		router: routerfake.New().WithCallFn(func(_ context.Context, req *internalsv1pb.InternalInvokeRequest) (*internalsv1pb.InternalInvokeResponse, error) {
			require.Nil(t, got, "the purge must be called once")
			got = req
			return nil, callErr
		}),
	}

	reminder := new(actorapi.Reminder)
	if data != nil {
		var err error
		reminder.Data, err = anypb.New(data)
		require.NoError(t, err)
	}
	err := f.GetOrCreate("wf-1").InvokeReminder(t.Context(), reminder)
	require.NotNil(t, got)
	return got, err
}

func TestInvokeReminder_Request(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		data           proto.Message
		expExecutionID []string
	}{
		"with an execution ID": {
			data:           wrapperspb.String("exec-1"),
			expExecutionID: []string{"exec-1"},
		},
		"without data":              {},
		"with data of another type": {data: durationpb.New(1)},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			req, err := invoke(t, test.data, nil)
			require.NoError(t, err)
			assert.Equal(t, todo.PurgeWorkflowStateMethod, req.GetMessage().GetMethod())
			assert.Equal(t, "workflow", req.GetActor().GetActorType())
			assert.Equal(t, "wf-1", req.GetActor().GetActorId())
			assert.Equal(t, []string{"true"}, req.GetMetadata()[todo.MetadataPurgeRetentionCall].GetValues())
			// The execution ID keeps the purge off a newer run of the same
			// instance ID.
			assert.Equal(t, test.expExecutionID, req.GetMetadata()[todo.MetadataPurgeRetentionExecutionID].GetValues())
		})
	}
}

// The reminder retries without a limit. An error which can never clear must
// be dropped, and an error which can clear must be returned: dropped, the
// state of the run is never purged.
func TestInvokeReminder_Errors(t *testing.T) {
	t.Parallel()

	wire := func(err error) error { return errors.New("rpc error: code = Unknown desc = " + err.Error()) }

	dropped := map[string]error{
		"already purged":           api.ErrInstanceNotFound,
		"already purged, remote":   wire(api.ErrInstanceNotFound),
		"superseded by a new run":  api.ErrNotCompleted,
		"superseded, remote":       wire(api.ErrNotCompleted),
		"stalled workflow":         api.ErrStalled,
		"stalled workflow, remote": wire(api.ErrStalled),
		"stalled actor":            targeterrors.NewStalled(),
	}
	for name, callErr := range dropped {
		t.Run("dropped: "+name, func(t *testing.T) {
			t.Parallel()
			_, err := invoke(t, nil, callErr)
			require.NoError(t, err)
		})
	}

	returned := map[string]error{
		"state store down":                        errors.New("connection refused"),
		"error which only mentions a dropped one": fmt.Errorf("%w: and the state store is down", api.ErrNotCompleted),
	}
	for name, callErr := range returned {
		t.Run("returned: "+name, func(t *testing.T) {
			t.Parallel()
			_, err := invoke(t, nil, callErr)
			require.ErrorIs(t, err, callErr)
		})
	}
}
