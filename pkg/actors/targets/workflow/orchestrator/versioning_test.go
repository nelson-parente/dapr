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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	wfenginestate "github.com/dapr/dapr/pkg/runtime/wfengine/state"
	"github.com/dapr/durabletask-go/api/protos"
	"github.com/dapr/durabletask-go/backend"
)

func Test_compactPatches(t *testing.T) {
	t.Parallel()

	started := func(v *protos.WorkflowVersion) *backend.HistoryEvent {
		return &protos.HistoryEvent{EventId: -1, EventType: &protos.HistoryEvent_WorkflowStarted{
			WorkflowStarted: &protos.WorkflowStartedEvent{Version: v},
		}}
	}
	version := func(name string, patches ...string) *protos.WorkflowVersion {
		v := &protos.WorkflowVersion{Patches: patches}
		if name != "" {
			v.Name = new(name)
		}
		return v
	}

	tests := map[string]struct {
		old      []*backend.HistoryEvent
		reported *protos.WorkflowVersion
		exp      *protos.WorkflowVersion
	}{
		"no version": {},
		"name without patches is kept": {
			reported: version("v1"),
			exp:      version("v1"),
		},
		"new patches without a name are kept": {
			reported: version("", "a"),
			exp:      version("", "a"),
		},
		"name is kept with new patches": {
			reported: version("v1", "a", "b"),
			exp:      version("v1", "a", "b"),
		},
		"name is kept when every patch is recorded": {
			old:      []*backend.HistoryEvent{started(version("v1", "a"))},
			reported: version("v1", "a"),
			exp:      version("v1"),
		},
		"name is kept when some patches are recorded": {
			old:      []*backend.HistoryEvent{started(version("v1", "a"))},
			reported: version("v1", "a", "a", "b"),
			exp:      version("v1", "a", "b"),
		},
		"recorded patches without a name leave no version": {
			old:      []*backend.HistoryEvent{started(version("", "a"))},
			reported: version("", "a"),
		},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			rs := &backend.WorkflowRuntimeState{
				OldEvents: test.old,
				NewEvents: []*backend.HistoryEvent{started(test.reported)},
			}
			compactPatches(rs)

			got := rs.GetNewEvents()[0].GetWorkflowStarted().GetVersion()
			assert.True(t, proto.Equal(test.exp, got), "expected %v, got %v", test.exp, got)
		})
	}

	t.Run("the first turn records the version that later turns read", func(t *testing.T) {
		t.Parallel()

		rs := &backend.WorkflowRuntimeState{NewEvents: []*backend.HistoryEvent{started(version("v1", "a"))}}
		compactPatches(rs)

		got := wfenginestate.WorkflowVersion(rs.GetNewEvents())
		require.NotNil(t, got)
		assert.Equal(t, "v1", got.GetValue())
	})
}
