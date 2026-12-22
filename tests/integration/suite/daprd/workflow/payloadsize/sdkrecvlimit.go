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

package payloadsize

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/connectivity"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/dapr/dapr/tests/integration/framework"
	"github.com/dapr/dapr/tests/integration/framework/iowriter/logger"
	"github.com/dapr/dapr/tests/integration/framework/process/daprd"
	"github.com/dapr/dapr/tests/integration/framework/process/logline"
	"github.com/dapr/dapr/tests/integration/framework/process/workflow"
	"github.com/dapr/dapr/tests/integration/suite"
	"github.com/dapr/durabletask-go/api"
	"github.com/dapr/durabletask-go/api/protos"
	"github.com/dapr/durabletask-go/client"
	"github.com/dapr/durabletask-go/task"
)

func init() {
	suite.Register(new(sdkrecvlimit))
}

// sdkrecvlimit verifies that daprd names the likely cause when a workflow
// work item is larger than the default gRPC receive limit (4 MiB) of the
// worker. daprd allows 16 MiB, so the payload-size check does not stall the
// workflow. The worker accepts 4 MiB, like a worker of an SDK release before
// Dapr 1.19, so it cannot receive the work item: its stream fails and it
// reconnects, and the execution is aborted again and again while the client
// sees RUNNING.
type sdkrecvlimit struct {
	workflow *workflow.Workflow
	logline  *logline.LogLine
}

func (s *sdkrecvlimit) Setup(t *testing.T) []framework.Option {
	s.logline = logline.New(t,
		logline.WithStdoutLineContains(
			"execution aborted: the workflow history is about",
			"workflow SDK releases before Dapr 1.19 accept a work item of at most",
		),
	)

	s.workflow = workflow.New(t,
		workflow.WithDaprdOptions(0,
			daprd.WithMaxBodySize("16Mi"),
			daprd.WithLogLineStdout(s.logline),
		),
	)

	return []framework.Option{
		framework.WithProcesses(s.logline, s.workflow),
	}
}

func (s *sdkrecvlimit) Run(t *testing.T, ctx context.Context) {
	s.workflow.WaitUntilRunning(t, ctx)

	// 5 MiB: more than the worker's 4 MiB receive limit, and far below 95% of
	// daprd's 16 MiB limit.
	result := strings.Repeat("x", 5<<20)

	reg := task.NewTaskRegistry()
	require.NoError(t, reg.AddWorkflowN("big-result", func(wctx *task.WorkflowContext) (any, error) {
		var out string
		if err := wctx.CallActivity("emit").Await(&out); err != nil {
			return nil, err
		}
		return len(out), nil
	}))
	require.NoError(t, reg.AddActivityN("emit", func(task.ActivityContext) (any, error) {
		return result, nil
	}))

	// The durabletask-go worker raises the receive limit of its work item
	// stream itself. The interceptor sets it back to the gRPC default, which
	// is what older SDK releases use.
	conn, err := grpc.NewClient(s.workflow.Dapr().GRPCAddress(),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithStreamInterceptor(func(ctx context.Context, desc *grpc.StreamDesc, cc *grpc.ClientConn, method string, streamer grpc.Streamer, opts ...grpc.CallOption) (grpc.ClientStream, error) {
			return streamer(ctx, desc, cc, method, append(opts, grpc.MaxCallRecvMsgSize(4<<20))...)
		}),
	)
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, conn.Close()) })
	conn.Connect()
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		assert.Equal(c, connectivity.Ready, conn.GetState())
	}, time.Second*10, time.Millisecond*10)

	wctx, cancel := context.WithCancel(ctx)
	t.Cleanup(cancel)
	cl := client.NewTaskHubGrpcClient(conn, logger.New(t))
	require.NoError(t, cl.StartWorkItemListener(wctx, reg))

	id, err := cl.ScheduleNewWorkflow(ctx, "big-result", api.WithInstanceID("sdk-recv-limit"))
	require.NoError(t, err)

	s.logline.EventuallyFoundAll(t)

	// The workflow does not progress and the client gets no error.
	md, err := cl.FetchWorkflowMetadata(ctx, id, api.WithFetchPayloads(false))
	require.NoError(t, err)
	assert.Equal(t, protos.OrchestrationStatus_ORCHESTRATION_STATUS_RUNNING.String(), md.GetRuntimeStatus().String())
}
