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

	"github.com/dapr/dapr/pkg/actors/api"
	"github.com/dapr/dapr/pkg/actors/internal/placement/loops"
	loopfake "github.com/dapr/kit/events/loop/fake"
)

// newClaims returns a placement whose loop answers lookups and locks with
// what answer returns, and counts the claims which were released.
func newClaims(lookup *loops.LookupResponse, claimCtx context.Context) (*placement, *int) {
	released := new(int)
	release := func(error) { *released++ }
	return &placement{
		hostname: "10.0.0.1",
		port:     "50002",
		loop: loopfake.New[loops.EventPlace]().WithEnqueue(func(e loops.EventPlace) {
			switch e := e.(type) {
			case *loops.LookupRequest:
				resp := *lookup
				if resp.Error == nil {
					resp.Context, resp.Cancel = claimCtx, release
				}
				e.Response <- &resp
			case *loops.LockRequest:
				e.Response <- &loops.LockResponse{Context: claimCtx, Cancel: release}
			}
		}),
	}, released
}

func TestLookupActor(t *testing.T) {
	t.Parallel()

	req := &api.LookupActorRequest{ActorType: "t1", ActorID: "a"}
	done, cancel := context.WithCancel(t.Context())
	cancel()

	t.Run("a found actor is returned with its claim", func(t *testing.T) {
		t.Parallel()
		p, released := newClaims(&loops.LookupResponse{Response: &api.LookupActorResponse{Address: "x:1"}}, t.Context())
		resp, ctx, release, err := p.LookupActor(t.Context(), req)
		require.NoError(t, err)
		assert.Equal(t, "x:1", resp.Address)
		require.NoError(t, ctx.Err())
		assert.Zero(t, *released, "the caller holds the claim")
		release(nil)
		assert.Equal(t, 1, *released)
	})

	t.Run("a failed lookup is returned", func(t *testing.T) {
		t.Parallel()
		lookupErr := errors.New("no host for actor type")
		p, _ := newClaims(&loops.LookupResponse{Error: lookupErr}, nil)
		_, _, _, err := p.LookupActor(t.Context(), req)
		require.ErrorIs(t, err, lookupErr)
	})

	t.Run("a claim which was drained already is not used", func(t *testing.T) {
		t.Parallel()
		p, _ := newClaims(&loops.LookupResponse{Response: new(api.LookupActorResponse)}, done)
		resp, _, _, err := p.LookupActor(t.Context(), req)
		require.ErrorIs(t, err, context.Canceled)
		assert.Nil(t, resp)
	})

	t.Run("a loop which never answers does not block a canceled caller", func(t *testing.T) {
		t.Parallel()
		p := &placement{loop: loopfake.New[loops.EventPlace]()}
		_, _, _, err := p.LookupActor(done, req)
		require.ErrorIs(t, err, context.Canceled)
	})
}

func TestLock(t *testing.T) {
	t.Parallel()

	done, cancel := context.WithCancel(t.Context())
	cancel()

	p, released := newClaims(nil, t.Context())
	ctx, release, err := p.Lock(t.Context(), "t1")
	require.NoError(t, err)
	require.NoError(t, ctx.Err())
	release(nil)
	assert.Equal(t, 1, *released)

	p, _ = newClaims(nil, done)
	_, _, err = p.Lock(t.Context(), "t1")
	require.ErrorIs(t, err, context.Canceled, "a drained claim must not be used")

	p = &placement{loop: loopfake.New[loops.EventPlace]()}
	_, _, err = p.Lock(done, "t1")
	require.ErrorIs(t, err, context.Canceled, "a loop which never answers must not block")
}

// IsActorHosted only asks a question. A claim it kept would hold up every
// later dissemination round until the drain timeout.
func TestIsActorHosted(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		lookup      *loops.LookupResponse
		exp         bool
		expReleased int
	}{
		"local":         {&loops.LookupResponse{Response: &api.LookupActorResponse{Address: "10.0.0.1:50002"}}, true, 1},
		"remote":        {&loops.LookupResponse{Response: &api.LookupActorResponse{Address: "10.0.0.2:50002"}}, false, 1},
		"no response":   {new(loops.LookupResponse), false, 1},
		"failed lookup": {&loops.LookupResponse{Error: errors.New("no host")}, false, 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p, released := newClaims(test.lookup, t.Context())
			assert.Equal(t, test.exp, p.IsActorHosted(t.Context(), "t1", "a"))
			assert.Equal(t, test.expReleased, *released)
		})
	}
}

func TestHaltActorTypes(t *testing.T) {
	t.Parallel()

	haltErr := errors.New("halt failed")
	p := &placement{loop: loopfake.New[loops.EventPlace]().WithEnqueue(func(e loops.EventPlace) {
		halt := e.(*loops.HaltActorTypes)
		assert.Equal(t, []string{"t1"}, halt.ActorTypes)
		halt.Done <- halt.Halt(t.Context())
	})}
	require.ErrorIs(t, p.HaltActorTypes(t.Context(), []string{"t1"}, func(context.Context) error { return haltErr }), haltErr)
	require.NoError(t, p.HaltActorTypes(t.Context(), []string{"t1"}, func(context.Context) error { return nil }))

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	p = &placement{loop: loopfake.New[loops.EventPlace]()}
	require.ErrorIs(t, p.HaltActorTypes(ctx, []string{"t1"}, nil), context.Canceled)
}
