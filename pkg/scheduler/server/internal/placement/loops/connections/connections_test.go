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

package connections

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
	loopfake "github.com/dapr/kit/events/loop/fake"
)

// sidecar is the far end of a placement stream.
type sidecar struct {
	grpc.ServerStream
	ctx    context.Context
	cancel context.CancelCauseFunc
	orders chan *schedulerv1pb.PlacementOrder
	// sending, when set, gets a value as each Send starts. Send then blocks
	// until the stream is canceled, as with a sidecar which stopped reading.
	sending chan struct{}
}

func newSidecar(t *testing.T) *sidecar {
	t.Helper()
	ctx, cancel := context.WithCancelCause(t.Context())
	return &sidecar{ctx: ctx, cancel: cancel, orders: make(chan *schedulerv1pb.PlacementOrder, 100)}
}

func (s *sidecar) Context() context.Context { return s.ctx }

func (s *sidecar) Recv() (*schedulerv1pb.ReportActorTypesRequest, error) {
	<-s.ctx.Done()
	return nil, s.ctx.Err()
}

func (s *sidecar) Send(o *schedulerv1pb.PlacementOrder) error {
	if s.sending != nil {
		s.sending <- struct{}{}
		<-s.ctx.Done()
		return s.ctx.Err()
	}
	s.orders <- o
	return nil
}

func (s *sidecar) add(addr string, types ...string) *loops.ConnAdd {
	return &loops.ConnAdd{
		Channel: s,
		Cancel:  s.cancel,
		Initial: &schedulerv1pb.ActorHost{Address: addr, AppId: "app", Namespace: "ns", ActorTypes: types},
	}
}

func (s *sidecar) order(t *testing.T, op schedulerv1pb.Operation) *schedulerv1pb.PlacementOrder {
	t.Helper()
	select {
	case o := <-s.orders:
		require.Equal(t, op, o.GetOperation())
		return o
	case <-time.After(10 * time.Second):
		require.Fail(t, "timed out waiting for a placement order")
		return nil
	}
}

// snapshot reads the three orders of a startup snapshot and returns the
// UPDATE.
func (s *sidecar) snapshot(t *testing.T) *schedulerv1pb.PlacementOrder {
	t.Helper()
	s.order(t, schedulerv1pb.Operation_OPERATION_LOCK)
	update := s.order(t, schedulerv1pb.Operation_OPERATION_UPDATE)
	s.order(t, schedulerv1pb.Operation_OPERATION_UNLOCK)
	return update
}

// newStreamTest is newTest with what handleAdd needs to run real stream
// loops.
func newStreamTest(t *testing.T) *connections {
	t.Helper()
	c := newTest(t)
	c.authz = authorizer.New(authorizer.Options{Security: securityfake.New()})
	c.nsLoop = loopfake.New[loops.EventNamespace]()
	t.Cleanup(func() { c.handleShutdown(&loops.Shutdown{Error: errors.New("test done")}) })
	return c
}

func (c *connections) ackRound(seq uint64, idxs ...uint64) {
	for _, op := range []schedulerv1pb.Operation{
		schedulerv1pb.Operation_OPERATION_LOCK,
		schedulerv1pb.Operation_OPERATION_UPDATE,
		schedulerv1pb.Operation_OPERATION_UNLOCK,
	} {
		for _, idx := range idxs {
			c.ack(idx, seq, op)
		}
	}
}

func TestHandleAdd(t *testing.T) {
	t.Parallel()

	c := newStreamTest(t)

	// The types of the first sidecar are not disseminated yet, so its
	// snapshot is empty and a round delivers them.
	sc0 := newSidecar(t)
	c.handleAdd(t.Context(), sc0.add("host-0:1", "t1"))
	assert.Empty(t, sc0.snapshot(t).GetTables().GetEntries())
	round1 := sc0.order(t, schedulerv1pb.Operation_OPERATION_LOCK)
	assert.Equal(t, []string{"t1"}, round1.GetActorTypes())

	// A sidecar which joins during the round is not a member of it. t1 is
	// held by the round, so the snapshot leaves it out.
	sc1 := newSidecar(t)
	c.handleAdd(t.Context(), sc1.add("host-1:1"))
	assert.NotContains(t, sc1.snapshot(t).GetTables().GetEntries(), "t1")
	assert.Len(t, c.rounds[round1.GetSeq()].members, 1)

	// Once the round completes, a follow-up round brings t1 to both.
	c.ackRound(round1.GetSeq(), 0)
	round2 := sc1.order(t, schedulerv1pb.Operation_OPERATION_LOCK)
	assert.Equal(t, []string{"t1"}, round2.GetActorTypes())
	c.ack(0, round2.GetSeq(), schedulerv1pb.Operation_OPERATION_LOCK)
	c.ack(1, round2.GetSeq(), schedulerv1pb.Operation_OPERATION_LOCK)
	update := sc1.order(t, schedulerv1pb.Operation_OPERATION_UPDATE)
	assert.Equal(t, map[string]uint64{"t1": 2}, update.GetVersions())
	assert.Contains(t, update.GetTables().GetEntries()["t1"].GetHosts(), "host-0:1")

	// With nothing in flight, a new sidecar gets the full tables at once.
	c.ack(0, round2.GetSeq(), schedulerv1pb.Operation_OPERATION_UPDATE)
	c.ack(1, round2.GetSeq(), schedulerv1pb.Operation_OPERATION_UPDATE)
	c.ack(0, round2.GetSeq(), schedulerv1pb.Operation_OPERATION_UNLOCK)
	c.ack(1, round2.GetSeq(), schedulerv1pb.Operation_OPERATION_UNLOCK)
	require.Empty(t, c.rounds)
	sc2 := newSidecar(t)
	c.handleAdd(t.Context(), sc2.add("host-2:1"))
	snapshot := sc2.snapshot(t)
	assert.Contains(t, snapshot.GetTables().GetEntries()["t1"].GetHosts(), "host-0:1")
	assert.Equal(t, map[string]uint64{"t1": 2}, snapshot.GetVersions())
	assert.Empty(t, c.rounds, "a sidecar with no actor types changes no table")
}

func TestHandleShutdown(t *testing.T) {
	t.Parallel()

	c := newStreamTest(t)
	c.coalesceWindow = time.Hour

	sidecars := []*sidecar{newSidecar(t), newSidecar(t)}
	c.handleAdd(t.Context(), sidecars[0].add("host-0:1", "t1"))
	c.handleAdd(t.Context(), sidecars[1].add("host-1:1", "t2"))
	c.startCoalesceTimer()
	require.NotNil(t, c.coalesceTimer)
	require.NotEmpty(t, c.rounds)

	// handleShutdown returns only after every stream loop has ended.
	cause := errors.New("scheduler lost placement leadership")
	c.handleShutdown(&loops.Shutdown{Error: cause})

	for i, sc := range sidecars {
		require.ErrorIs(t, context.Cause(sc.ctx), cause, "stream %d", i)
	}
	assert.Nil(t, c.coalesceTimer)
	assert.Empty(t, c.streams)
	assert.Empty(t, c.rounds)
	assert.Empty(t, c.lockedTypes)
	assert.Empty(t, c.pendingTypes)
	assert.Empty(t, c.readyTypes)
	assert.Empty(t, c.oneshots)
	assert.Empty(t, c.store.Types())
}

// A sidecar which stopped reading blocks its stream loop in Send. That must
// not keep the scheduler from giving up the placement leadership.
func TestHandleShutdownWithBlockedSend(t *testing.T) {
	t.Parallel()

	c := newStreamTest(t)
	sc := newSidecar(t)
	sc.sending = make(chan struct{}, 100)
	c.handleAdd(t.Context(), sc.add("host-0:1", "t1"))
	select {
	case <-sc.sending:
	case <-time.After(10 * time.Second):
		require.Fail(t, "timed out waiting for the first send")
	}

	cause := errors.New("scheduler lost placement leadership")
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.handleShutdown(&loops.Shutdown{Error: cause})
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		// Unblock the stream loop, so the test ends.
		sc.cancel(nil)
		<-done
		require.Fail(t, "shutdown is blocked by a send")
	}
	require.ErrorIs(t, context.Cause(sc.ctx), cause)
}

// Changes which arrive during a round are batched into one round once the
// coalesce window ends.
func TestCoalesceWindow(t *testing.T) {
	t.Parallel()

	c := newTest(t)
	fired := make(chan loops.EventConnections, 10)
	c.loop = loopfake.New[loops.EventConnections]().
		WithEnqueue(func(e loops.EventConnections) { fired <- e })
	c.coalesceWindow = 10 * time.Millisecond

	fs := c.addFakeStream(0)
	c.addFakeStream(1)
	c.report(0, "t1")
	seq := lastLock(t, fs).Seq

	// t1 changes while its round holds it.
	c.report(1, "t1")
	c.ackRound(seq, 0, 1)
	require.NotNil(t, c.coalesceTimer)

	// Not even an unlocked type starts a round while the window is open.
	c.report(1, "t1", "t2")
	assert.Empty(t, c.rounds)

	select {
	case e := <-fired:
		require.IsType(t, new(loops.CoalesceFire), e)
	case <-time.After(10 * time.Second):
		require.Fail(t, "the coalesce timer did not fire")
	}
	c.handleCoalesceFire()

	require.Len(t, c.rounds, 1)
	assert.Equal(t, []string{"t1", "t2"}, lastLock(t, fs).Types)
	assert.Empty(t, c.pendingTypes)
	assert.Empty(t, fired, "the timer is armed once per window")
}
