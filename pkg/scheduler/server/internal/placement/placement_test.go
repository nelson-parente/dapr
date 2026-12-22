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
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/dapr/dapr/pkg/healthz"
	schedulerv1pb "github.com/dapr/dapr/pkg/proto/scheduler/v1"
	securityfake "github.com/dapr/dapr/pkg/security/fake"
)

type fakeStream struct {
	grpc.ServerStream
	ctx    context.Context
	recvCh chan *schedulerv1pb.ReportActorTypesRequest
	sentCh chan *schedulerv1pb.PlacementOrder
}

func (f *fakeStream) Context() context.Context { return f.ctx }

func (f *fakeStream) Recv() (*schedulerv1pb.ReportActorTypesRequest, error) {
	select {
	case req := <-f.recvCh:
		return req, nil
	case <-f.ctx.Done():
		return nil, f.ctx.Err()
	}
}

func (f *fakeStream) Send(o *schedulerv1pb.PlacementOrder) error {
	f.sentCh <- o
	return nil
}

// serve calls ReportActorTypes with first as the first message. As the gRPC
// server does, it ends the stream context once the handler returns.
func serve(t *testing.T, p Interface, first *schedulerv1pb.ReportActorTypesRequest) (*fakeStream, context.CancelFunc, <-chan error) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	s := &fakeStream{
		ctx:    ctx,
		recvCh: make(chan *schedulerv1pb.ReportActorTypesRequest, 1),
		sentCh: make(chan *schedulerv1pb.PlacementOrder, 100),
	}
	s.recvCh <- first
	errCh := make(chan error, 1)
	go func() {
		defer cancel()
		errCh <- p.ReportActorTypes(s)
	}()
	return s, cancel, errCh
}

func hostReport(addr string) *schedulerv1pb.ReportActorTypesRequest {
	return &schedulerv1pb.ReportActorTypesRequest{
		Msg: &schedulerv1pb.ReportActorTypesRequest_Report{Report: &schedulerv1pb.ActorHost{
			Namespace: "ns1", AppId: "app", Address: addr, ActorTypes: []string{"t1"},
		}},
	}
}

func await(t *testing.T, errCh <-chan error) error {
	t.Helper()
	select {
	case err := <-errCh:
		return err
	case <-time.After(10 * time.Second):
		require.Fail(t, "timed out")
		return nil
	}
}

func newPlacement(t *testing.T, enabled bool) (Interface, healthz.Healthz) {
	t.Helper()
	hz := healthz.New()
	return New(Options{
		Enabled:            enabled,
		ID:                 "scheduler-0",
		Security:           securityfake.New(),
		Healthz:            hz,
		DisseminateTimeout: time.Minute,
	}), hz
}

// run runs p until the test ends or the returned function is called, which
// returns the error of Run.
func run(t *testing.T, p Interface, hz healthz.Healthz) func() error {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	errCh := make(chan error, 1)
	go func() { errCh <- p.Run(ctx) }()
	require.Eventually(t, hz.IsReady, 10*time.Second, time.Millisecond)
	t.Cleanup(cancel)
	return func() error {
		cancel()
		return await(t, errCh)
	}
}

func TestDisabled(t *testing.T) {
	t.Parallel()

	p, hz := newPlacement(t, false)
	stop := run(t, p, hz)

	p.SetLeader(true)
	_, _, errCh := serve(t, p, hostReport("host-0:1"))
	assert.Equal(t, codes.Unimplemented, status.Code(await(t, errCh)),
		"sidecars fall back to the placement service on Unimplemented only")

	require.ErrorIs(t, stop(), context.Canceled)
	assert.False(t, hz.IsReady())
}

func TestReportActorTypesIsRefused(t *testing.T) {
	t.Parallel()

	t.Run("when not running", func(t *testing.T) {
		t.Parallel()
		p, _ := newPlacement(t, true)
		p.SetLeader(true)
		_, _, errCh := serve(t, p, hostReport("host-0:1"))
		assert.Equal(t, codes.FailedPrecondition, status.Code(await(t, errCh)))
	})

	t.Run("when not the leader", func(t *testing.T) {
		t.Parallel()
		p, hz := newPlacement(t, true)
		run(t, p, hz)
		p.SetOnStreamsChange(func() { assert.Fail(t, "a refused stream must not be counted") })
		_, _, errCh := serve(t, p, hostReport("host-0:1"))
		err := await(t, errCh)
		assert.Equal(t, codes.FailedPrecondition, status.Code(err))
		assert.ErrorContains(t, err, `scheduler "scheduler-0" is not the placement leader`)
	})

	t.Run("on a first message which is not a valid report", func(t *testing.T) {
		t.Parallel()
		p, hz := newPlacement(t, true)
		run(t, p, hz)
		p.SetLeader(true)

		_, _, errCh := serve(t, p, &schedulerv1pb.ReportActorTypesRequest{
			Msg: &schedulerv1pb.ReportActorTypesRequest_Ack{Ack: new(schedulerv1pb.PlacementOrderAck)},
		})
		err := await(t, errCh)
		assert.Equal(t, codes.InvalidArgument, status.Code(err))
		require.ErrorContains(t, err, "first message must be a host report")

		_, _, errCh = serve(t, p, hostReport(""))
		assert.Equal(t, codes.InvalidArgument, status.Code(await(t, errCh)))
		assert.False(t, p.HasPlacementStreams())
	})
}

// The handoff between placement authorities reads the stream count, so every
// way a stream can end must bring it back to zero.
func TestStreamCount(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		end    func(p Interface, cancel context.CancelFunc, stop func() error)
		expErr func(t *testing.T, err error)
	}{
		"sidecar disconnects": {
			end: func(_ Interface, cancel context.CancelFunc, _ func() error) { cancel() },
			expErr: func(t *testing.T, err error) {
				require.ErrorIs(t, err, context.Canceled)
			},
		},
		"leadership is lost": {
			end: func(p Interface, _ context.CancelFunc, _ func() error) { p.SetLeader(false) },
			expErr: func(t *testing.T, err error) {
				assert.Equal(t, codes.FailedPrecondition, status.Code(err))
			},
		},
		"scheduler shuts down": {
			end: func(_ Interface, _ context.CancelFunc, stop func() error) { stop() },
			expErr: func(t *testing.T, err error) {
				assert.Equal(t, codes.Unavailable, status.Code(err))
			},
		},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			p, hz := newPlacement(t, true)
			stop := run(t, p, hz)
			var changes atomic.Int64
			p.SetOnStreamsChange(func() { changes.Add(1) })
			p.SetLeader(true)
			assert.False(t, p.HasPlacementStreams())

			s, cancel, errCh := serve(t, p, hostReport("host-0:1"))
			select {
			case <-s.sentCh:
			case <-time.After(10 * time.Second):
				require.Fail(t, "timed out waiting for the first order")
			}
			assert.True(t, p.HasPlacementStreams())
			assert.Equal(t, int64(1), changes.Load())

			test.end(p, cancel, stop)
			test.expErr(t, await(t, errCh))
			assert.False(t, p.HasPlacementStreams())
			assert.Equal(t, int64(2), changes.Load())
		})
	}
}

func TestReportActorTypesRecvError(t *testing.T) {
	t.Parallel()

	p, hz := newPlacement(t, true)
	run(t, p, hz)
	p.SetLeader(true)

	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(errors.New("gone"))
	err := p.ReportActorTypes(&fakeStream{ctx: ctx, recvCh: make(chan *schedulerv1pb.ReportActorTypesRequest)})
	require.ErrorIs(t, err, context.Canceled)
	assert.False(t, p.HasPlacementStreams())
}
