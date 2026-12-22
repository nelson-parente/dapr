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

package wrapper

import (
	"context"
	"net"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	v1pb "github.com/dapr/dapr/pkg/proto/scheduler/v1"
	"github.com/dapr/dapr/pkg/runtime/scheduler/client"
	"github.com/dapr/dapr/pkg/runtime/scheduler/internal/clients"
	securityfake "github.com/dapr/dapr/pkg/security/fake"
)

// scheduler answers every unary call with the error of errFn, which gets the
// number of the call, starting at 1.
type scheduler struct {
	v1pb.UnimplementedSchedulerServer
	calls atomic.Int64
	errFn func(call int64) error
}

func (s *scheduler) answer() error { return s.errFn(s.calls.Add(1)) }

func (s *scheduler) ScheduleJob(context.Context, *v1pb.ScheduleJobRequest) (*v1pb.ScheduleJobResponse, error) {
	return new(v1pb.ScheduleJobResponse), s.answer()
}

func (s *scheduler) GetJob(context.Context, *v1pb.GetJobRequest) (*v1pb.GetJobResponse, error) {
	return new(v1pb.GetJobResponse), s.answer()
}

func (s *scheduler) ListJobs(context.Context, *v1pb.ListJobsRequest) (*v1pb.ListJobsResponse, error) {
	return new(v1pb.ListJobsResponse), s.answer()
}

func (s *scheduler) DeleteJob(context.Context, *v1pb.DeleteJobRequest) (*v1pb.DeleteJobResponse, error) {
	return new(v1pb.DeleteJobResponse), s.answer()
}

func (s *scheduler) DeleteByMetadata(context.Context, *v1pb.DeleteByMetadataRequest) (*v1pb.DeleteByMetadataResponse, error) {
	return new(v1pb.DeleteByMetadataResponse), s.answer()
}

func (s *scheduler) DeleteByNamePrefix(context.Context, *v1pb.DeleteByNamePrefixRequest) (*v1pb.DeleteByNamePrefixResponse, error) {
	return new(v1pb.DeleteByNamePrefixResponse), s.answer()
}

func newWrapper(t *testing.T, errFn func(int64) error) (client.Interface, *scheduler) {
	t.Helper()

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	sched := &scheduler{errFn: errFn}
	srv := grpc.NewServer()
	v1pb.RegisterSchedulerServer(srv, sched)
	errCh := make(chan error, 1)
	go func() { errCh <- srv.Serve(lis) }()
	t.Cleanup(func() {
		srv.Stop()
		require.NoError(t, <-errCh)
	})

	cl := clients.New(clients.Options{Security: securityfake.New()})
	require.NoError(t, cl.Reload(t.Context(), []string{lis.Addr().String()}))
	return New(Options{Clients: cl}), sched
}

// A scheduler which shuts down cancels the calls in flight on it. The caller
// did not cancel anything, so the call must reach the next scheduler rather
// than fail: a lost ScheduleJob is a lost reminder.
func TestCanceledBySchedulerIsRetried(t *testing.T) {
	t.Parallel()

	calls := map[string]func(ctx context.Context, w client.Interface) (any, error){
		"ScheduleJob": func(ctx context.Context, w client.Interface) (any, error) {
			return w.ScheduleJob(ctx, new(v1pb.ScheduleJobRequest))
		},
		"GetJob": func(ctx context.Context, w client.Interface) (any, error) {
			return w.GetJob(ctx, new(v1pb.GetJobRequest))
		},
		"ListJobs": func(ctx context.Context, w client.Interface) (any, error) {
			return w.ListJobs(ctx, new(v1pb.ListJobsRequest))
		},
		"DeleteJob": func(ctx context.Context, w client.Interface) (any, error) {
			return w.DeleteJob(ctx, new(v1pb.DeleteJobRequest))
		},
		"DeleteByMetadata": func(ctx context.Context, w client.Interface) (any, error) {
			return w.DeleteByMetadata(ctx, new(v1pb.DeleteByMetadataRequest))
		},
		"DeleteByNamePrefix": func(ctx context.Context, w client.Interface) (any, error) {
			return w.DeleteByNamePrefix(ctx, new(v1pb.DeleteByNamePrefixRequest))
		},
	}

	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w, sched := newWrapper(t, func(n int64) error {
				if n == 1 {
					return status.Error(codes.Canceled, "scheduler is shutting down")
				}
				return nil
			})
			resp, err := call(t.Context(), w)
			require.NoError(t, err)
			assert.NotNil(t, resp)
			assert.Equal(t, int64(2), sched.calls.Load())
		})
	}
}

func TestOtherErrorsAreNotRetried(t *testing.T) {
	t.Parallel()

	for _, code := range []codes.Code{
		codes.AlreadyExists, codes.ResourceExhausted, codes.Unavailable, codes.DeadlineExceeded,
	} {
		t.Run(code.String(), func(t *testing.T) {
			t.Parallel()
			w, sched := newWrapper(t, func(int64) error { return status.Error(code, "no") })
			_, err := w.ScheduleJob(t.Context(), new(v1pb.ScheduleJobRequest))
			assert.Equal(t, code, status.Code(err))
			assert.Equal(t, int64(1), sched.calls.Load())
		})
	}
}

func TestCanceledByCallerIsNotRetried(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	w, sched := newWrapper(t, func(int64) error {
		cancel()
		return status.Error(codes.Canceled, "canceled")
	})
	_, err := w.ScheduleJob(ctx, new(v1pb.ScheduleJobRequest))
	assert.Equal(t, codes.Canceled, status.Code(err))
	assert.Equal(t, int64(1), sched.calls.Load())
}

func TestDisabledClients(t *testing.T) {
	t.Parallel()

	cl := clients.New(clients.Options{Security: securityfake.New()})
	cl.Disable()
	_, err := New(Options{Clients: cl}).ScheduleJob(t.Context(), new(v1pb.ScheduleJobRequest))
	require.ErrorContains(t, err, "disabled")
}
