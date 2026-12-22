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

package loadbalance

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dapr/dapr/tests/integration/framework"
	fgrpc "github.com/dapr/dapr/tests/integration/framework/grpc"
	"github.com/dapr/dapr/tests/integration/framework/iowriter/logger"
	"github.com/dapr/dapr/tests/integration/framework/process/workflow"
	"github.com/dapr/dapr/tests/integration/suite"
	"github.com/dapr/durabletask-go/api"
	"github.com/dapr/durabletask-go/api/protos"
	"github.com/dapr/durabletask-go/client"
	"github.com/dapr/durabletask-go/task"
)

func init() {
	suite.Register(new(movestorm))
}

// movestorm keeps moving activity keys while activities start and finish: a
// worker connects to daprd 2 and disconnects from it again and again, so its
// share of the keys goes there and back. Workers on daprds 0 and 1 stay, and
// every result goes through a load balancer to all three daprds. Results are
// so reported before, during and after placement rounds. The last worker stays
// on daprd 2, and every workflow must then complete.
type movestorm struct {
	workflow *workflow.Workflow
}

func (m *movestorm) Setup(t *testing.T) []framework.Option {
	m.workflow = workflow.NewClustered(t, 3)
	return []framework.Option{framework.WithProcesses(m.workflow)}
}

func (m *movestorm) Run(t *testing.T, ctx context.Context) {
	m.workflow.WaitUntilRunning(t, ctx)

	var ran atomic.Int32
	registry := func() *task.TaskRegistry {
		reg := task.NewTaskRegistry()
		require.NoError(t, reg.AddWorkflowN("storm", func(ctx *task.WorkflowContext) (any, error) {
			for step := range 3 {
				tasks := make([]task.Task, 3)
				for i := range tasks {
					tasks[i] = ctx.CallActivity("work", task.WithActivityInput(step*3+i))
				}
				for _, tsk := range tasks {
					if err := tsk.Await(nil); err != nil {
						return nil, err
					}
				}
			}
			return nil, nil
		}))
		require.NoError(t, reg.AddActivityN("work", func(actx task.ActivityContext) (any, error) {
			ran.Add(1)
			var in int
			if err := actx.GetInput(&in); err != nil {
				return nil, err
			}
			time.Sleep(time.Millisecond * time.Duration(300+100*in))
			return in, nil
		}))
		return reg
	}

	all := fgrpc.LoadBalance(t,
		m.workflow.DaprN(0).GRPCConn(t, ctx),
		m.workflow.DaprN(1).GRPCConn(t, ctx),
		m.workflow.DaprN(2).GRPCConn(t, ctx),
	)
	clients := make([]*client.TaskHubGrpcClient, 2)
	for i := range 2 {
		route := &balancedReports{ClientConnInterface: m.workflow.DaprN(i).GRPCConn(t, ctx)}
		route.all.Store(&all)
		clients[i] = client.NewTaskHubGrpcClient(route, logger.New(t))
		require.NoError(t, clients[i].StartWorkItemListener(ctx, registry()))
		m.workflow.WaitForConnectedWorkersN(t, ctx, i, 1)
	}

	stormCtx, stop := context.WithTimeout(ctx, time.Second*14)
	defer stop()
	var lock sync.Mutex
	var ids []api.InstanceID
	var wg sync.WaitGroup
	for i := range 2 {
		wg.Go(func() {
			for stormCtx.Err() == nil {
				id, err := clients[i].ScheduleNewWorkflow(stormCtx, "storm")
				if err == nil {
					lock.Lock()
					ids = append(ids, id)
					lock.Unlock()
				}
				time.Sleep(time.Millisecond * 200)
			}
		})
	}

	// The last worker stays on daprd 2, so the keys end up moved away: a key
	// that comes back brings a result parked at its former owner with it.
	moves := 1
	for {
		worker := m.workflow.ConnectWorkerN(t, ctx, 2, registry())
		time.Sleep(time.Millisecond * 900)
		if stormCtx.Err() != nil {
			break
		}
		worker.Disconnect(t)
		time.Sleep(time.Millisecond * 600)
		moves += 2
	}
	wg.Wait()

	require.NotEmpty(t, ids)
	// The count is taken here, not in the wait below, whose last round can
	// still run when the wait gives up.
	stuck := func() []api.InstanceID {
		var out []api.InstanceID
		for _, id := range ids {
			meta, err := clients[0].FetchWorkflowMetadata(ctx, id)
			if err != nil || meta.GetRuntimeStatus() != protos.OrchestrationStatus_ORCHESTRATION_STATUS_COMPLETED {
				out = append(out, id)
			}
		}
		return out
	}
	assert.EventuallyWithT(t, func(c *assert.CollectT) {
		assert.Empty(c, stuck(), "workflows that did not complete after the moves stopped")
	}, time.Second*18, time.Millisecond*500)
	t.Logf("result: %d of %d workflows stuck, %d activities run for %d scheduled, %d moves", len(stuck()), len(ids), ran.Load(), len(ids)*9, moves)
}
