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

package versioning

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dapr/dapr/tests/integration/framework"
	"github.com/dapr/dapr/tests/integration/framework/process/workflow"
	wf "github.com/dapr/dapr/tests/integration/framework/workflow"
	"github.com/dapr/dapr/tests/integration/suite"
	"github.com/dapr/durabletask-go/api"
	"github.com/dapr/durabletask-go/backend"
	"github.com/dapr/durabletask-go/task"
)

func init() {
	suite.Register(new(patched))
}

// patched: an instance of a versioned workflow that also uses a patch stays on
// the version it started on after a newer version becomes the latest.
type patched struct {
	workflow *workflow.Workflow
}

func (p *patched) Setup(t *testing.T) []framework.Option {
	p.workflow = workflow.New(t)
	return []framework.Option{framework.WithProcesses(p.workflow)}
}

func (p *patched) Run(t *testing.T, ctx context.Context) {
	p.workflow.WaitUntilRunning(t, ctx)

	// The output is the version that ran the instance to completion.
	version := func(name string, patch bool) task.Workflow {
		return func(ctx *task.WorkflowContext) (any, error) {
			if patch {
				ctx.IsPatched("patch1")
			}
			if err := ctx.WaitForSingleEvent("Continue", -1).Await(nil); err != nil {
				return nil, err
			}
			return name, nil
		}
	}

	// v2 of "keeps" has the same patch as v1. v2 of "removes" does not.
	workflows := map[string]bool{"keeps": true, "removes": false}

	for name := range workflows {
		require.NoError(t, p.workflow.Registry().AddVersionedWorkflowN(name, "v1", true, version("v1", true)))
	}
	workerCtx, cancelWorker := context.WithCancel(ctx)
	t.Cleanup(cancelWorker)
	client := p.workflow.BackendClient(t, workerCtx)

	ids := make(map[string]api.InstanceID, len(workflows))
	for name := range workflows {
		id, err := client.ScheduleNewWorkflow(ctx, name)
		require.NoError(t, err)
		wf.WaitForWorkflowStartedEvent(t, ctx, client, id)
		ids[name] = id
	}

	// v2 becomes the latest version, and v1 stays registered.
	cancelWorker()
	p.workflow.WaitForNoConnectedWorkersN(t, ctx, 0)
	p.workflow.ResetRegistry(t)
	for name, patch := range workflows {
		require.NoError(t, p.workflow.Registry().AddVersionedWorkflowN(name, "v1", false, version("v1", true)))
		require.NoError(t, p.workflow.Registry().AddVersionedWorkflowN(name, "v2", true, version("v2", patch)))
	}
	client = p.workflow.BackendClient(t, ctx)

	for name := range workflows {
		t.Run(name, func(t *testing.T) {
			require.NoError(t, client.RaiseEvent(ctx, ids[name], "Continue"))

			var meta *backend.WorkflowMetadata
			require.EventuallyWithT(t, func(c *assert.CollectT) {
				var err error
				meta, err = client.FetchWorkflowMetadata(ctx, ids[name])
				if assert.NoError(c, err) {
					assert.Contains(c, []api.OrchestrationStatus{
						api.RUNTIME_STATUS_COMPLETED,
						api.RUNTIME_STATUS_STALLED,
					}, meta.GetRuntimeStatus())
				}
			}, time.Second*20, time.Millisecond*10)

			assert.Equal(t, api.RUNTIME_STATUS_COMPLETED.String(), meta.GetRuntimeStatus().String())
			assert.Equal(t, `"v1"`, meta.GetOutput().GetValue())
			assert.Equal(t, "v1", meta.GetVersion().GetValue())

			hist, err := client.GetInstanceHistory(ctx, ids[name])
			require.NoError(t, err)
			for _, e := range hist.GetEvents() {
				if ws := e.GetWorkflowStarted(); ws != nil {
					assert.Equal(t, "v1", ws.GetVersion().GetName())
				}
			}
		})
	}
}
