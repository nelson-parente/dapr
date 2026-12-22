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

package stream

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"

	schedulerv1pb "github.com/dapr/dapr/pkg/proto/scheduler/v1"
	"github.com/dapr/dapr/pkg/scheduler/server/internal/placement/authorizer"
	"github.com/dapr/dapr/pkg/scheduler/server/internal/placement/loops"
	securityfake "github.com/dapr/dapr/pkg/security/fake"
	"github.com/dapr/kit/events/loop"
	loopfake "github.com/dapr/kit/events/loop/fake"
)

type fakeChannel struct {
	grpc.ServerStream
	ctx    context.Context
	recvCh chan *schedulerv1pb.ReportActorTypesRequest
	sendFn func(*schedulerv1pb.PlacementOrder) error
}

func (f *fakeChannel) Context() context.Context { return f.ctx }

func (f *fakeChannel) Recv() (*schedulerv1pb.ReportActorTypesRequest, error) {
	select {
	case req := <-f.recvCh:
		return req, nil
	case <-f.ctx.Done():
		return nil, f.ctx.Err()
	}
}

func (f *fakeChannel) Send(order *schedulerv1pb.PlacementOrder) error {
	return f.sendFn(order)
}

type harness struct {
	loop   loop.Interface[loops.EventStream]
	events chan loops.EventNamespace
	recvCh chan *schedulerv1pb.ReportActorTypesRequest
	ctx    context.Context
}

// start runs a stream loop for index 7 of namespace ns1. sendFn may be nil
// when the test sends no orders.
func start(t *testing.T, sendFn func(*schedulerv1pb.PlacementOrder) error) *harness {
	t.Helper()

	ctx, cancel := context.WithCancelCause(t.Context())
	h := &harness{
		events: make(chan loops.EventNamespace, 10),
		recvCh: make(chan *schedulerv1pb.ReportActorTypesRequest, 10),
		ctx:    ctx,
	}

	h.loop = New(t.Context(), Options{
		IDx: 7,
		Add: &loops.ConnAdd{
			Channel: &fakeChannel{ctx: ctx, recvCh: h.recvCh, sendFn: sendFn},
			Cancel:  cancel,
			Initial: host("ns1", "10.0.0.1:1"),
		},
		NamespaceLoop: loopfake.New[loops.EventNamespace]().
			WithEnqueue(func(e loops.EventNamespace) { h.events <- e }),
		Authorizer: authorizer.New(authorizer.Options{Security: securityfake.New()}),
	})

	errCh := make(chan error, 1)
	go func() { errCh <- h.loop.Run(t.Context()) }()
	t.Cleanup(func() {
		h.loop.Close(&loops.StreamShutdown{Error: errors.New("test done")})
		require.NoError(t, <-errCh)
	})

	return h
}

func (h *harness) event(t *testing.T) loops.EventNamespace {
	t.Helper()
	select {
	case e := <-h.events:
		return e
	case <-time.After(10 * time.Second):
		require.Fail(t, "timed out waiting for a namespace event")
		return nil
	}
}

func (h *harness) closeEvent(t *testing.T) *loops.ConnCloseStream {
	t.Helper()
	e := h.event(t)
	closed, ok := e.(*loops.ConnCloseStream)
	require.True(t, ok, "expected ConnCloseStream, got %T", e)
	assert.Equal(t, uint64(7), closed.StreamIDx)
	assert.Equal(t, "ns1", closed.Namespace)
	return closed
}

func host(ns, addr string, types ...string) *schedulerv1pb.ActorHost {
	return &schedulerv1pb.ActorHost{Namespace: ns, AppId: "app", Address: addr, ActorTypes: types}
}

func reportMsg(h *schedulerv1pb.ActorHost) *schedulerv1pb.ReportActorTypesRequest {
	return &schedulerv1pb.ReportActorTypesRequest{
		Msg: &schedulerv1pb.ReportActorTypesRequest_Report{Report: h},
	}
}

func TestRecvForwardsReportsAndAcks(t *testing.T) {
	t.Parallel()

	h := start(t, nil)

	h.recvCh <- reportMsg(host("ns1", "10.0.0.1:1", "t1"))
	h.recvCh <- &schedulerv1pb.ReportActorTypesRequest{
		Msg: &schedulerv1pb.ReportActorTypesRequest_Ack{Ack: &schedulerv1pb.PlacementOrderAck{
			Operation: schedulerv1pb.Operation_OPERATION_UPDATE,
			Seq:       42,
		}},
	}

	report, ok := h.event(t).(*loops.ReportedTypes)
	require.True(t, ok)
	assert.Equal(t, uint64(7), report.StreamIDx)
	assert.Equal(t, []string{"t1"}, report.Host.GetActorTypes())

	ack, ok := h.event(t).(*loops.Ack)
	require.True(t, ok)
	assert.Equal(t, uint64(7), ack.StreamIDx)
	assert.Equal(t, "ns1", ack.Namespace)
	assert.Equal(t, uint64(42), ack.Seq)
	assert.Equal(t, schedulerv1pb.Operation_OPERATION_UPDATE, ack.Operation)
}

// A message the stream refuses must close the stream, and must not reach the
// placement state.
func TestRecvRefusedMessageClosesStream(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		msg    *schedulerv1pb.ReportActorTypesRequest
		expErr string
	}{
		"report for another namespace": {
			msg:    reportMsg(host("ns2", "10.0.0.1:1", "t1")),
			expErr: `reported namespace "ns2", expected "ns1"`,
		},
		"report which fails authorization": {
			msg:    reportMsg(host("ns1", "", "t1")),
			expErr: "host address, app ID and namespace must be provided",
		},
		"message with no content": {
			msg:    new(schedulerv1pb.ReportActorTypesRequest),
			expErr: "unknown message type",
		},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := start(t, nil)
			h.recvCh <- test.msg
			require.ErrorContains(t, h.closeEvent(t).Error, test.expErr)
		})
	}
}

// A failed send and the receive which fails because of it both end the
// stream. The namespace counts its streams by close events, so only one may
// be reported.
func TestStreamCloseIsReportedOnce(t *testing.T) {
	t.Parallel()

	sendErr := errors.New("send failed")
	h := start(t, func(*schedulerv1pb.PlacementOrder) error { return sendErr })

	h.loop.Enqueue(&loops.SendLock{Seq: 1, Types: []string{"t1"}})
	require.ErrorIs(t, h.closeEvent(t).Error, sendErr)

	// Close returns once the receive goroutine has ended too.
	h.loop.Close(&loops.StreamShutdown{Error: errors.New("closed")})
	assert.Empty(t, h.events)
}

func TestSendSnapshot(t *testing.T) {
	t.Parallel()

	t.Run("lock, update and unlock are sent in order", func(t *testing.T) {
		t.Parallel()

		orders := make(chan *schedulerv1pb.PlacementOrder, 3)
		h := start(t, func(o *schedulerv1pb.PlacementOrder) error {
			orders <- o
			return nil
		})

		tables := &schedulerv1pb.PlacementTables{
			Entries: map[string]*schedulerv1pb.PlacementTable{"t1": {}},
		}
		h.loop.Enqueue(&loops.SendSnapshot{Seq: 3, Versions: map[string]uint64{"t1": 5}, Tables: tables})

		for _, op := range []schedulerv1pb.Operation{
			schedulerv1pb.Operation_OPERATION_LOCK,
			schedulerv1pb.Operation_OPERATION_UPDATE,
			schedulerv1pb.Operation_OPERATION_UNLOCK,
		} {
			select {
			case o := <-orders:
				assert.Equal(t, op, o.GetOperation())
				assert.Equal(t, uint64(3), o.GetSeq())
				assert.Equal(t, "ns1", o.GetNamespace())
				assert.Empty(t, o.GetActorTypes(), "a snapshot covers all actor types")
				if op == schedulerv1pb.Operation_OPERATION_UPDATE {
					assert.Equal(t, map[string]uint64{"t1": 5}, o.GetVersions())
					assert.Contains(t, o.GetTables().GetEntries(), "t1")
				}
			case <-time.After(10 * time.Second):
				require.Fail(t, "timed out waiting for an order")
			}
		}
	})

	for name, failAt := range map[string]int{"lock": 1, "update": 2, "unlock": 3} {
		t.Run("a failed "+name+" ends the snapshot", func(t *testing.T) {
			t.Parallel()

			var sent int
			sendErr := errors.New("send failed")
			h := start(t, func(*schedulerv1pb.PlacementOrder) error {
				sent++
				if sent == failAt {
					return sendErr
				}
				return nil
			})

			h.loop.Enqueue(&loops.SendSnapshot{Seq: 1})
			require.ErrorIs(t, h.closeEvent(t).Error, sendErr)
			h.loop.Close(&loops.StreamShutdown{Error: errors.New("closed")})
			assert.Equal(t, failAt, sent)
		})
	}
}

func TestShutdownCancelsStreamWithCause(t *testing.T) {
	t.Parallel()

	h := start(t, nil)
	cause := errors.New("lost leadership")
	h.loop.Close(&loops.StreamShutdown{Error: cause})

	require.ErrorIs(t, context.Cause(h.ctx), cause)
	h.closeEvent(t)
}
