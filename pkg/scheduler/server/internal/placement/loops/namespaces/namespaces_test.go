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

package namespaces

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	schedulerv1pb "github.com/dapr/dapr/pkg/proto/scheduler/v1"
	"github.com/dapr/dapr/pkg/scheduler/server/internal/placement/authorizer"
	"github.com/dapr/dapr/pkg/scheduler/server/internal/placement/loops"
	securityfake "github.com/dapr/dapr/pkg/security/fake"
	"github.com/dapr/kit/events/loop"
	loopfake "github.com/dapr/kit/events/loop/fake"
)

const timeout = 10 * time.Second

// sidecar is the far end of a placement stream. It acks every order it is
// sent and publishes the tables of the UPDATE orders.
type sidecar struct {
	grpc.ServerStream
	ctx     context.Context
	cancel  context.CancelCauseFunc
	acks    chan *schedulerv1pb.ReportActorTypesRequest
	updates chan *schedulerv1pb.PlacementOrder
}

func (s *sidecar) Context() context.Context { return s.ctx }

func (s *sidecar) Recv() (*schedulerv1pb.ReportActorTypesRequest, error) {
	select {
	case req := <-s.acks:
		return req, nil
	case <-s.ctx.Done():
		return nil, s.ctx.Err()
	}
}

func (s *sidecar) Send(o *schedulerv1pb.PlacementOrder) error {
	if o.GetOperation() == schedulerv1pb.Operation_OPERATION_UPDATE {
		s.updates <- o
	}
	s.acks <- &schedulerv1pb.ReportActorTypesRequest{
		Msg: &schedulerv1pb.ReportActorTypesRequest_Ack{Ack: &schedulerv1pb.PlacementOrderAck{
			Operation: o.GetOperation(),
			Seq:       o.GetSeq(),
		}},
	}
	return nil
}

// connect adds a stream for a host of the given namespace to the loop.
func connect(t *testing.T, l loop.Interface[loops.EventNamespace], ns, addr string, types ...string) *sidecar {
	t.Helper()
	ctx, cancel := context.WithCancelCause(t.Context())
	s := &sidecar{
		ctx:     ctx,
		cancel:  cancel,
		acks:    make(chan *schedulerv1pb.ReportActorTypesRequest, 100),
		updates: make(chan *schedulerv1pb.PlacementOrder, 100),
	}
	l.Enqueue(&loops.ConnAdd{
		Channel: s,
		Cancel:  cancel,
		Initial: &schedulerv1pb.ActorHost{Namespace: ns, AppId: "app", Address: addr, ActorTypes: types},
	})
	return s
}

// awaitType returns the hosts of the first UPDATE which covers actorType.
func (s *sidecar) awaitType(t *testing.T, actorType string) map[string]*schedulerv1pb.PlacementHost {
	t.Helper()
	deadline := time.After(timeout)
	for {
		select {
		case o := <-s.updates:
			if table, ok := o.GetTables().GetEntries()[actorType]; ok {
				return table.GetHosts()
			}
		case <-deadline:
			require.Fail(t, "timed out waiting for a table", "actor type %s", actorType)
		}
	}
}

func (s *sidecar) awaitClosed(t *testing.T, code codes.Code, msg string) {
	t.Helper()
	select {
	case <-s.ctx.Done():
	case <-time.After(timeout):
		require.Fail(t, "timed out waiting for the stream to close")
	}
	err := context.Cause(s.ctx)
	assert.Equal(t, code, status.Code(err), "%v", err)
	assert.ErrorContains(t, err, msg)
}

func start(t *testing.T) loop.Interface[loops.EventNamespace] {
	t.Helper()
	l := New(Options{
		Authorizer:         authorizer.New(authorizer.Options{Security: securityfake.New()}),
		DisseminateTimeout: time.Minute,
	})
	errCh := make(chan error, 1)
	go func() { errCh <- l.Run(t.Context()) }()
	t.Cleanup(func() {
		l.Close(new(loops.Shutdown))
		require.NoError(t, <-errCh)
	})
	return l
}

func TestAddIsRefusedByFollower(t *testing.T) {
	t.Parallel()

	l := start(t)
	connect(t, l, "ns1", "host-0:1", "t1").
		awaitClosed(t, codes.FailedPrecondition, "not the placement leader")
}

func TestNamespacesAreIsolated(t *testing.T) {
	t.Parallel()

	l := start(t)
	l.Enqueue(&loops.SetLeader{Leader: true})

	// The same actor type in two namespaces must never share a table.
	a := connect(t, l, "ns1", "host-a:1", "t1")
	b := connect(t, l, "ns2", "host-b:1", "t1")

	hostsA, hostsB := a.awaitType(t, "t1"), b.awaitType(t, "t1")
	assert.Len(t, hostsA, 1)
	assert.Contains(t, hostsA, "host-a:1")
	assert.Len(t, hostsB, 1)
	assert.Contains(t, hostsB, "host-b:1")
}

// Two schedulers must not serve placement at the same time, so losing the
// leadership closes the streams of every namespace, and nothing of the old
// session may survive into the next one.
func TestLeadershipLossDropsAllStreamsAndState(t *testing.T) {
	t.Parallel()

	l := start(t)
	l.Enqueue(&loops.SetLeader{Leader: true})
	a := connect(t, l, "ns1", "host-a:1", "t1")
	b := connect(t, l, "ns2", "host-b:1", "t1")
	a.awaitType(t, "t1")
	b.awaitType(t, "t1")

	l.Enqueue(&loops.SetLeader{Leader: false})
	a.awaitClosed(t, codes.FailedPrecondition, "lost placement leadership")
	b.awaitClosed(t, codes.FailedPrecondition, "lost placement leadership")
	connect(t, l, "ns1", "host-c:1", "t1").
		awaitClosed(t, codes.FailedPrecondition, "not the placement leader")

	l.Enqueue(&loops.SetLeader{Leader: true})
	hosts := connect(t, l, "ns1", "host-d:1", "t1").awaitType(t, "t1")
	assert.Len(t, hosts, 1)
	assert.Contains(t, hosts, "host-d:1")
}

func TestRepeatedSetLeaderKeepsStreams(t *testing.T) {
	t.Parallel()

	l := start(t)
	l.Enqueue(&loops.SetLeader{Leader: true})
	a := connect(t, l, "ns1", "host-a:1", "t1")
	a.awaitType(t, "t1")

	l.Enqueue(&loops.SetLeader{Leader: true})
	b := connect(t, l, "ns1", "host-b:1", "t1")
	assert.Len(t, b.awaitType(t, "t1"), 2)
	assert.NoError(t, a.ctx.Err())
}

func TestShutdownClosesStreamsAsUnavailable(t *testing.T) {
	t.Parallel()

	l := start(t)
	l.Enqueue(&loops.SetLeader{Leader: true})
	a := connect(t, l, "ns1", "host-a:1", "t1")
	a.awaitType(t, "t1")

	l.Close(new(loops.Shutdown))
	a.awaitClosed(t, codes.Unavailable, "shutting down")
}

// The connections loop confirms an empty namespace asynchronously. A stream
// can join between its last stream closing and that confirmation, and must
// keep the namespace alive.
func TestCloseNamespace(t *testing.T) {
	t.Parallel()

	var closed int
	var routed []loops.EventConnections
	n := &namespaces{namespaces: map[string]*connectionsLoop{
		"ns1": {
			connections: 1,
			loop: loopfake.New[loops.EventConnections]().
				WithEnqueue(func(e loops.EventConnections) { routed = append(routed, e) }).
				WithClose(func(loops.EventConnections) { closed++ }),
		},
	}}

	handle := func(e loops.EventNamespace) {
		t.Helper()
		require.NoError(t, n.Handle(t.Context(), e))
	}

	handle(&loops.ConnCloseNamespace{Namespace: "ns1"})
	assert.Contains(t, n.namespaces, "ns1", "a namespace with a stream must stay")
	assert.Zero(t, closed)

	handle(&loops.ConnCloseStream{Namespace: "ns1"})
	assert.Zero(t, n.namespaces["ns1"].connections)
	assert.Len(t, routed, 1)

	// A second close of the same stream must not wrap the unsigned count.
	handle(&loops.ConnCloseStream{Namespace: "ns1"})
	assert.Zero(t, n.namespaces["ns1"].connections)

	handle(&loops.ConnCloseNamespace{Namespace: "ns1"})
	assert.NotContains(t, n.namespaces, "ns1")
	assert.Equal(t, 1, closed)

	// Events of streams which outlived their namespace are dropped.
	routed = nil
	handle(&loops.ConnCloseNamespace{Namespace: "ns1"})
	handle(&loops.ConnCloseStream{Namespace: "ns1"})
	handle(&loops.Ack{Namespace: "ns1"})
	handle(&loops.ReportedTypes{Host: &schedulerv1pb.ActorHost{Namespace: "ns1"}})
	assert.Empty(t, routed)
	assert.Equal(t, 1, closed)
}

func TestNamespaceIsRecreatedAfterLastStreamCloses(t *testing.T) {
	t.Parallel()

	l := start(t)
	l.Enqueue(&loops.SetLeader{Leader: true})
	a := connect(t, l, "ns1", "host-a:1", "t1")
	a.awaitType(t, "t1")
	a.cancel(errors.New("sidecar left"))

	// Whether the new stream arrives before or after the teardown, it must be
	// served.
	hosts := connect(t, l, "ns1", "host-b:1", "t2").awaitType(t, "t2")
	assert.Contains(t, hosts, "host-b:1")
}

func TestConnectionsLoopFailureStopsPlacement(t *testing.T) {
	t.Parallel()

	cause := errors.New("boom")
	err := new(namespaces).Handle(t.Context(), &loops.ConnLoopFailed{Namespace: "ns1", Error: cause})
	require.ErrorIs(t, err, cause)
	require.ErrorContains(t, err, "ns1")
}
