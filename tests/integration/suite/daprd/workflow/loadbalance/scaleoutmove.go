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
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"

	"github.com/dapr/dapr/tests/integration/framework"
	fgrpc "github.com/dapr/dapr/tests/integration/framework/grpc"
	"github.com/dapr/dapr/tests/integration/framework/iowriter/logger"
	"github.com/dapr/dapr/tests/integration/framework/process/daprd"
	"github.com/dapr/dapr/tests/integration/framework/process/workflow"
	"github.com/dapr/dapr/tests/integration/suite"
	"github.com/dapr/durabletask-go/api"
	"github.com/dapr/durabletask-go/api/protos"
	"github.com/dapr/durabletask-go/client"
	"github.com/dapr/durabletask-go/task"
)

func init() {
	suite.Register(new(scaleoutmove))
}

// scaleoutmove scales an application from two daprds to three while a fan-out
// of activities runs. Each worker streams from its own daprd, and the workers'
// results go through a load balancer to all three. Placement moves about a
// third of the activity keys to the new daprd, so a result can reach a daprd
// that did not dispatch the activity, and be forwarded to a key owner that did
// not dispatch it either. Every workflow must complete, and no activity may
// run again.
type scaleoutmove struct {
	workflow *workflow.Workflow
	joiner   *daprd.Daprd
}

func (s *scaleoutmove) Setup(t *testing.T) []framework.Option {
	s.workflow = workflow.NewClustered(t, 2)
	s.joiner = s.workflow.NewDaprd(t, daprd.WithAppID(s.workflow.Dapr().AppID()))
	return []framework.Option{framework.WithProcesses(s.workflow)}
}

// balancedReports sends each activity result to the next of the daprds, and
// every other call to the embedded connection. all is set once every daprd
// runs, before any activity returns.
type balancedReports struct {
	grpc.ClientConnInterface
	all atomic.Pointer[grpc.ClientConnInterface]
}

func (b *balancedReports) Invoke(ctx context.Context, method string, args, reply any, opts ...grpc.CallOption) error {
	if method == protos.TaskHubSidecarService_CompleteActivityTask_FullMethodName {
		if all := b.all.Load(); all != nil {
			return (*all).Invoke(ctx, method, args, reply, opts...)
		}
	}
	return b.ClientConnInterface.Invoke(ctx, method, args, reply, opts...)
}

func (s *scaleoutmove) Run(t *testing.T, ctx context.Context) {
	s.workflow.WaitUntilRunning(t, ctx)

	const (
		instances = 12
		fanout    = 6
	)
	releaseCtx, release := context.WithCancel(ctx)
	t.Cleanup(release)
	var ran atomic.Int32
	registry := func() *task.TaskRegistry {
		reg := task.NewTaskRegistry()
		require.NoError(t, reg.AddWorkflowN("scaleout", func(ctx *task.WorkflowContext) (any, error) {
			tasks := make([]task.Task, fanout)
			for i := range tasks {
				tasks[i] = ctx.CallActivity("hold", task.WithActivityInput(i))
			}
			var sum int
			for _, tsk := range tasks {
				var out int
				if err := tsk.Await(&out); err != nil {
					return nil, err
				}
				sum += out
			}
			return sum, nil
		}))
		require.NoError(t, reg.AddActivityN("hold", func(actx task.ActivityContext) (any, error) {
			var in int
			if err := actx.GetInput(&in); err != nil {
				return nil, err
			}
			ran.Add(1)
			<-releaseCtx.Done()
			return in, nil
		}))
		return reg
	}

	routes := make([]*balancedReports, 2)
	clients := make([]*client.TaskHubGrpcClient, 2)
	for i := range 2 {
		routes[i] = &balancedReports{ClientConnInterface: s.workflow.DaprN(i).GRPCConn(t, ctx)}
		clients[i] = client.NewTaskHubGrpcClient(routes[i], logger.New(t))
		require.NoError(t, clients[i].StartWorkItemListener(ctx, registry()))
		s.workflow.WaitForConnectedWorkersN(t, ctx, i, 1)
	}

	ids := make([]api.InstanceID, instances)
	for i := range ids {
		id, err := clients[i%2].ScheduleNewWorkflow(ctx, "scaleout")
		require.NoError(t, err)
		ids[i] = id
	}
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		assert.Equal(c, int32(instances*fanout), ran.Load())
	}, time.Second*15, time.Millisecond*10)

	s.workflow.Join(t, ctx, s.joiner, registry())
	all := fgrpc.LoadBalance(t,
		s.workflow.DaprN(0).GRPCConn(t, ctx),
		s.workflow.DaprN(1).GRPCConn(t, ctx),
		s.joiner.GRPCConn(t, ctx),
	)
	for _, r := range routes {
		r.all.Store(&all)
	}
	release()

	// The count is taken here, not in the wait below, whose last round can
	// still run when the wait gives up.
	stuck := func() []api.InstanceID {
		var out []api.InstanceID
		for _, id := range ids {
			meta, err := clients[0].FetchWorkflowMetadata(ctx, id)
			if err != nil || meta.GetRuntimeStatus() != protos.OrchestrationStatus_ORCHESTRATION_STATUS_COMPLETED ||
				meta.GetOutput().GetValue() != "15" {
				out = append(out, id)
			}
		}
		return out
	}
	assert.EventuallyWithT(t, func(c *assert.CollectT) {
		assert.Empty(c, stuck(), "workflows that did not complete with every activity's result")
	}, time.Second*15, time.Millisecond*200)
	assert.Equal(t, int32(instances*fanout), ran.Load(), "no activity may run again")
	t.Logf("result: %d of %d workflows stuck, %d activities run for %d scheduled", len(stuck()), instances, ran.Load(), instances*fanout)
}
