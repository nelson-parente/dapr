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

package placement

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dapr/dapr/pkg/actors/internal/placement/loops"
	loopfake "github.com/dapr/kit/events/loop/fake"
)

// newConnected returns a placement whose current stream is idx, and the
// events its dissemination loop gets.
func newConnected(idx uint64) (*placement, *[]loops.EventDiss) {
	events := new([]loops.EventDiss)
	return &placement{
		idx:      idx,
		report:   &loops.Report{Address: "host:1", AppID: "app", Namespace: "ns"},
		dissLoop: loopfake.New[loops.EventDiss]().WithEnqueue(func(e loops.EventDiss) { *events = append(*events, e) }),
	}, events
}

// Orders of a closed stream can still be queued when the next stream is up.
// Applied, they would install the tables of the previous placement leader.
func TestOrderOfPreviousStreamIsDropped(t *testing.T) {
	t.Parallel()

	p, events := newConnected(2)
	require.NoError(t, p.Handle(t.Context(), &loops.StreamOrder{IDx: 1, Order: new(loops.Order)}))
	assert.Empty(t, *events)

	current := &loops.StreamOrder{IDx: 2, Order: new(loops.Order)}
	require.NoError(t, p.Handle(t.Context(), current))
	assert.Equal(t, []loops.EventDiss{current}, *events)
}

func TestRequestsWaitForStream(t *testing.T) {
	t.Parallel()

	lookup, lock := new(loops.LookupRequest), new(loops.LockRequest)

	// With no stream they wait for the next connect, in order.
	p := new(placement)
	require.NoError(t, p.Handle(t.Context(), lookup))
	require.NoError(t, p.Handle(t.Context(), lock))
	assert.Equal(t, []loops.EventLookup{lookup, lock}, p.lookups)

	p, events := newConnected(1)
	require.NoError(t, p.Handle(t.Context(), lookup))
	require.NoError(t, p.Handle(t.Context(), lock))
	assert.Equal(t, []loops.EventDiss{lookup, lock}, *events)
	assert.Empty(t, p.lookups)
}

func TestHaltActorTypesEvent(t *testing.T) {
	t.Parallel()

	haltErr := errors.New("halt failed")
	newHalt := func() (*loops.HaltActorTypes, *int) {
		calls := new(int)
		return &loops.HaltActorTypes{
			ActorTypes: []string{"t1"},
			Halt:       func(context.Context) error { *calls++; return haltErr },
			Done:       make(chan error, 1),
		}, calls
	}

	// With no stream there is no claim to drain.
	halt, calls := newHalt()
	require.NoError(t, new(placement).Handle(t.Context(), halt), "a failed halt must not stop the loop")
	assert.Equal(t, 1, *calls)
	require.ErrorIs(t, <-halt.Done, haltErr)

	// With a stream the disseminator drains the claims first.
	halt, calls = newHalt()
	p, events := newConnected(1)
	require.NoError(t, p.Handle(t.Context(), halt))
	assert.Zero(t, *calls)
	assert.Equal(t, []loops.EventDiss{halt}, *events)
}

func TestUpdateTypes(t *testing.T) {
	t.Parallel()

	// With no stream the types wait for the initial report.
	p := &placement{report: new(loops.Report)}
	require.NoError(t, p.Handle(t.Context(), &loops.UpdateTypes{ActorTypes: []string{"t1"}}))
	assert.Equal(t, []string{"t1"}, p.report.ActorTypes)

	// Each report is a copy: the stream loop reads it while this loop goes on
	// to change its own.
	p, events := newConnected(1)
	require.NoError(t, p.Handle(t.Context(), &loops.UpdateTypes{ActorTypes: []string{"t1", "t2"}}))
	p.report.ActorTypes[0] = "changed"
	require.Len(t, *events, 1)
	report := (*events)[0].(*loops.ReportHost).Report
	assert.Equal(t, []string{"t1", "t2"}, report.ActorTypes)
	assert.Equal(t, "host:1", report.Address)
	assert.Equal(t, "app", report.AppID)
	assert.Equal(t, "ns", report.Namespace)
}
