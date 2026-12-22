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
	"fmt"

	"google.golang.org/protobuf/proto"

	diag "github.com/dapr/dapr/pkg/diagnostics"
	wfenginestate "github.com/dapr/dapr/pkg/runtime/wfengine/state"
	"github.com/dapr/dapr/pkg/runtime/wfengine/todo"
	"github.com/dapr/durabletask-go/api/protos"
	"github.com/dapr/durabletask-go/backend"
)

// errPayloadSizeExceeded is returned by activityPayloadOversize when the
// synthesized ActivityRequest would exceed the gRPC stream's send threshold.
var errPayloadSizeExceeded = errors.New("activity payload exceeds max gRPC body size")

// payloadStallNumerator and payloadStallDenominator define the fraction of the
// gRPC server's max message size at which the orchestrator stalls a workflow
// rather than letting the GetWorkItems stream send fail with
// ResourceExhausted. The headroom covers the WorkflowStarted event that the
// engine appends in applyWorkItem and gRPC framing overhead.
const (
	payloadStallNumerator   = 95
	payloadStallDenominator = 100
)

// workflowPayloadOversize reports whether the WorkflowRequest the executor
// will build for this run would exceed the gRPC stream's send threshold. It
// also returns the payload size it measured.
// folded carries the fold-held completions taken into this turn: they ride
// the request but never live in state.Inbox, so they must be counted here.
// A non-positive maxRequestBodySize signals "no limit" (matching the dapr
// HTTP server's convention) and disables both the stall check and the
// size-ratio metric (the ratio is undefined without a limit). The returned
// size is then 0.
func (o *orchestrator) workflowPayloadOversize(ctx context.Context, state *wfenginestate.State, folded []*backend.HistoryEvent, workflowName string) (protos.StalledReason, string, int, bool) {
	if o.maxRequestBodySize <= 0 {
		return 0, "", 0, false
	}

	size := proto.Size(state.IncomingHistory)
	for _, e := range state.History {
		size += proto.Size(e)
	}
	for _, e := range state.Inbox {
		size += proto.Size(e)
	}
	for _, e := range folded {
		size += proto.Size(e)
	}

	diag.DefaultWorkflowMonitoring.WorkflowPayloadSizeRatio(ctx, workflowName, float64(size)/float64(o.maxRequestBodySize))

	threshold := (o.maxRequestBodySize * payloadStallNumerator) / payloadStallDenominator
	if size <= threshold {
		return 0, "", size, false
	}

	return protos.StalledReason_PAYLOAD_SIZE_EXCEEDED,
		fmt.Sprintf("Workflow payload size %d bytes exceeds %d%% of max gRPC body size %d bytes; increase daprd --max-body-size and restart to resume",
			size, payloadStallNumerator, o.maxRequestBodySize),
		size,
		true
}

// sdkDefaultMaxRecvMsgSize is the default maximum receive message size (4
// MiB) of the gRPC libraries. Some workflow SDK releases before Dapr 1.19 keep
// this default for work items, unless the application raises it.
const sdkDefaultMaxRecvMsgSize = 4 << 20

// executionAbortedError returns the error for a workflow work item that the
// worker did not complete. A worker whose gRPC channel accepts less than the
// sidecar's --max-body-size cannot receive a larger work item: the stream
// fails, the worker reconnects and the same work item is aborted again, with
// no error for the client. When the payload is larger than the default receive
// limit, the error names this possible cause.
// payloadSize is the size of the full workflow history. A warm stateful stream
// sends only the new events, so the text does not say that the work item
// carried this size. A new stream always receives the full history.
func executionAbortedError(payloadSize int) error {
	if payloadSize <= sdkDefaultMaxRecvMsgSize {
		return todo.ErrExecutionAborted
	}
	return fmt.Errorf("%w: the workflow history is about %d bytes, and some workflow SDK releases before Dapr 1.19 accept a work item of at most %d bytes by default; "+
		"if the worker uses such a release, upgrade the SDK, or set its maximum gRPC receive message size to at least the daprd --max-body-size value",
		todo.ErrExecutionAborted, payloadSize, sdkDefaultMaxRecvMsgSize)
}

// activityPayloadOversize reports whether the ActivityRequest the executor
// will build for this dispatch would exceed the gRPC stream's send threshold.
// Returns nil when the payload fits, or a wrapped errPayloadSizeExceeded that
// runWorkflow uses to stall the parent workflow. A non-positive
// maxRequestBodySize disables both the stall check and the ratio metric.
func (o *orchestrator) activityPayloadOversize(ctx context.Context, payload proto.Message, e *backend.HistoryEvent, workflowName string) error {
	if o.maxRequestBodySize <= 0 {
		return nil
	}

	size := proto.Size(payload)
	ts := e.GetTaskScheduled()

	diag.DefaultWorkflowMonitoring.ActivityPayloadSizeRatio(ctx, workflowName, ts.GetName(), float64(size)/float64(o.maxRequestBodySize))

	threshold := (o.maxRequestBodySize * payloadStallNumerator) / payloadStallDenominator
	if size <= threshold {
		return nil
	}

	return fmt.Errorf("activity '%s::%d' payload %d bytes exceeds %d%% of max gRPC body size %d bytes; increase daprd --max-body-size and restart to resume: %w",
		ts.GetName(), e.GetEventId(), size, payloadStallNumerator, o.maxRequestBodySize, errPayloadSizeExceeded)
}
