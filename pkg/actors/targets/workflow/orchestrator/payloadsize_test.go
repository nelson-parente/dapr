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
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/dapr/dapr/pkg/runtime/wfengine/todo"
)

func Test_executionAbortedError(t *testing.T) {
	tests := map[string]struct {
		size int
		hint bool
	}{
		"no size measured":                 {size: 0},
		"at the SDK default receive limit": {size: sdkDefaultMaxRecvMsgSize},
		"above the SDK default limit":      {size: sdkDefaultMaxRecvMsgSize + 1, hint: true},
		"16 MiB payload":                   {size: 16 << 20, hint: true},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			err := executionAbortedError(test.size)
			require.ErrorIs(t, err, todo.ErrExecutionAborted)
			if !test.hint {
				assert.Equal(t, todo.ErrExecutionAborted, err)
				return
			}
			// The size is the full history. On a warm stream, the work item
			// carries only the new events, so the text must not claim that
			// the work item carried this size.
			assert.Contains(t, err.Error(), "execution aborted: the workflow history is about "+strconv.Itoa(test.size)+" bytes")
			assert.Contains(t, err.Error(), "workflow SDK releases before Dapr 1.19 accept a work item of at most 4194304 bytes by default")
			assert.Contains(t, err.Error(), "--max-body-size")
		})
	}
}

func Test_workflowPayloadOversize_returnsSize(t *testing.T) {
	const instanceID = "test-payload-size"
	h := newWakeHarness(t, instanceID, false)
	h.primeRunning(t, instanceID, 7)

	var want int
	for _, e := range h.orch.state.History {
		want += proto.Size(e)
	}
	for _, e := range h.orch.state.Inbox {
		want += proto.Size(e)
	}
	want += proto.Size(h.orch.state.IncomingHistory)
	require.Positive(t, want)

	h.orch.maxRequestBodySize = 4 << 20
	_, _, size, oversize := h.orch.workflowPayloadOversize(t.Context(), h.orch.state, nil, "wf")
	assert.False(t, oversize)
	assert.Equal(t, want, size)

	h.orch.maxRequestBodySize = 0
	_, _, size, oversize = h.orch.workflowPayloadOversize(t.Context(), h.orch.state, nil, "wf")
	assert.False(t, oversize)
	assert.Zero(t, size, "no limit means no measurement")
}
