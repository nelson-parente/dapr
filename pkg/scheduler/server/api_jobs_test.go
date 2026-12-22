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

package server

import (
	"context"
	"errors"
	"testing"

	"github.com/diagridio/go-etcd-cron/api"
	apierrors "github.com/diagridio/go-etcd-cron/api/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.etcd.io/etcd/api/v3/v3rpc/rpctypes"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/wrapperspb"

	schedulerv1pb "github.com/dapr/dapr/pkg/proto/scheduler/v1"
	cronfake "github.com/dapr/dapr/pkg/scheduler/server/internal/cron/fake"
	"github.com/dapr/dapr/pkg/scheduler/server/internal/serialize"
	securityfake "github.com/dapr/dapr/pkg/security/fake"
)

// fakeCron implements the calls the job API makes. A call a test does not
// expect panics on the nil embedded interface or function.
type fakeCron struct {
	api.Interface
	add            func(name string, job *api.Job) error
	addIfNotExists func(name string, job *api.Job) error
	get            func(name string) (*api.Job, error)
	list           func(prefix string) (*api.ListResponse, error)
	deletePrefixes func(prefixes ...string) error
}

func (f *fakeCron) Add(_ context.Context, name string, job *api.Job) error { return f.add(name, job) }

func (f *fakeCron) AddIfNotExists(_ context.Context, name string, job *api.Job) error {
	return f.addIfNotExists(name, job)
}

func (f *fakeCron) Get(_ context.Context, name string) (*api.Job, error) { return f.get(name) }

func (f *fakeCron) List(_ context.Context, prefix string) (*api.ListResponse, error) {
	return f.list(prefix)
}

func (f *fakeCron) DeletePrefixes(_ context.Context, prefixes ...string) error {
	return f.deletePrefixes(prefixes...)
}

func newAPIServer(c *fakeCron) *Server {
	return &Server{
		serializer: serialize.New(serialize.Options{Security: securityfake.New()}),
		cron: cronfake.New().WithClient(func(context.Context) (api.Interface, error) {
			return c, nil
		}),
	}
}

func jobMeta(appID string) *schedulerv1pb.JobMetadata {
	return &schedulerv1pb.JobMetadata{
		Namespace: "ns", AppId: appID,
		Target: &schedulerv1pb.JobTargetMetadata{
			Type: &schedulerv1pb.JobTargetMetadata_Job{Job: new(schedulerv1pb.TargetJob)},
		},
	}
}

func reminderMeta(actorType, actorID string) *schedulerv1pb.JobMetadata {
	return &schedulerv1pb.JobMetadata{
		Namespace: "ns", AppId: "app",
		Target: &schedulerv1pb.JobTargetMetadata{
			Type: &schedulerv1pb.JobTargetMetadata_Actor{Actor: &schedulerv1pb.TargetActorReminder{
				Type: actorType, Id: actorID,
			}},
		},
	}
}

func TestScheduleJob(t *testing.T) {
	t.Parallel()

	request := func(overwrite bool) *schedulerv1pb.ScheduleJobRequest {
		return &schedulerv1pb.ScheduleJobRequest{
			Name:      "job1",
			Metadata:  jobMeta("app"),
			Overwrite: overwrite,
			Job:       &schedulerv1pb.Job{DueTime: new("10s"), Ttl: new("1h"), Repeats: new(uint32(3)), Schedule: new("@daily")},
		}
	}

	t.Run("overwrite selects how the job is added", func(t *testing.T) {
		t.Parallel()
		for _, overwrite := range []bool{true, false} {
			var added, addedIfNotExists int
			check := func(name string, job *api.Job) {
				assert.Equal(t, "app||ns||app||job1", name)
				assert.Equal(t, "10s", job.GetDueTime())
				assert.Equal(t, "1h", job.GetTtl())
				assert.Equal(t, uint32(3), job.GetRepeats())
				assert.Equal(t, "@daily", job.GetSchedule())
			}
			s := newAPIServer(&fakeCron{
				add:            func(name string, job *api.Job) error { added++; check(name, job); return nil },
				addIfNotExists: func(name string, job *api.Job) error { addedIfNotExists++; check(name, job); return nil },
			})
			_, err := s.ScheduleJob(t.Context(), request(overwrite))
			require.NoError(t, err)
			if overwrite {
				assert.Equal(t, []int{1, 0}, []int{added, addedIfNotExists})
			} else {
				assert.Equal(t, []int{0, 1}, []int{added, addedIfNotExists})
			}
		}
	})

	t.Run("a request with no job is refused", func(t *testing.T) {
		t.Parallel()
		req := request(true)
		req.Job = nil
		_, err := newAPIServer(new(fakeCron)).ScheduleJob(t.Context(), req)
		assert.Equal(t, codes.InvalidArgument, status.Code(err))
	})

	// Clients retry on the code: a full database read as Unknown is retried
	// without end, and a duplicate read as anything but AlreadyExists fails a
	// create which has succeeded.
	for name, test := range map[string]struct {
		err     error
		expCode codes.Code
	}{
		"job exists":                 {apierrors.NewJobAlreadyExists("job1"), codes.AlreadyExists},
		"etcd is full, client error": {rpctypes.ErrNoSpace, codes.ResourceExhausted},
		"etcd is full, server error": {rpctypes.ErrGRPCNoSpace, codes.ResourceExhausted},
		"cron is closed":             {errors.New("cron is closed"), codes.Unknown},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newAPIServer(&fakeCron{addIfNotExists: func(string, *api.Job) error { return test.err }})
			_, err := s.ScheduleJob(t.Context(), request(false))
			require.Error(t, err)
			assert.Equal(t, test.expCode, status.Code(err))
		})
	}
}

func TestGetJob(t *testing.T) {
	t.Parallel()

	req := &schedulerv1pb.GetJobRequest{Name: "job1", Metadata: jobMeta("app")}

	t.Run("found", func(t *testing.T) {
		t.Parallel()
		s := newAPIServer(&fakeCron{get: func(name string) (*api.Job, error) {
			assert.Equal(t, "app||ns||app||job1", name)
			return &api.Job{Schedule: new("@daily")}, nil
		}})
		resp, err := s.GetJob(t.Context(), req)
		require.NoError(t, err)
		assert.Equal(t, "@daily", resp.GetJob().GetSchedule())
	})

	t.Run("not found", func(t *testing.T) {
		t.Parallel()
		s := newAPIServer(&fakeCron{get: func(string) (*api.Job, error) { return nil, nil }})
		_, err := s.GetJob(t.Context(), req)
		assert.Equal(t, codes.NotFound, status.Code(err))
	})
}

func TestListJobs(t *testing.T) {
	t.Parallel()

	namedJob := func(t *testing.T, key string, meta *schedulerv1pb.JobMetadata) *api.NamedJob {
		t.Helper()
		data, err := anypb.New(meta)
		require.NoError(t, err)
		return &api.NamedJob{Name: key, Job: &api.Job{Metadata: data, DueTime: new("1s")}}
	}
	list := func(t *testing.T, jobs ...*api.NamedJob) (*schedulerv1pb.ListJobsResponse, error) {
		t.Helper()
		s := newAPIServer(&fakeCron{list: func(prefix string) (*api.ListResponse, error) {
			assert.Equal(t, "actorreminder||ns||t1||", prefix)
			return &api.ListResponse{Jobs: jobs}, nil
		}})
		return s.ListJobs(t.Context(), &schedulerv1pb.ListJobsRequest{Metadata: reminderMeta("t1", "")})
	}

	t.Run("names are recovered when an ID or a name holds the separator", func(t *testing.T) {
		t.Parallel()
		resp, err := list(t,
			namedJob(t, "dapr/jobs/actorreminder||ns||t1||a||r1", reminderMeta("t1", "a")),
			namedJob(t, "dapr/jobs/actorreminder||ns||t1||a||b||r2", reminderMeta("t1", "a||b")),
			namedJob(t, "dapr/jobs/actorreminder||ns||t1||a||b||r2", reminderMeta("t1", "a")),
		)
		require.NoError(t, err)

		var got [][2]string
		for _, j := range resp.GetJobs() {
			got = append(got, [2]string{j.GetMetadata().GetTarget().GetActor().GetId(), j.GetName()})
			assert.Equal(t, "1s", j.GetJob().GetDueTime())
		}
		assert.Equal(t, [][2]string{{"a", "r1"}, {"a||b", "r2"}, {"a", "b||r2"}}, got)
	})

	t.Run("a key which does not match its metadata is an error", func(t *testing.T) {
		t.Parallel()
		_, err := list(t, namedJob(t, "dapr/jobs/actorreminder||ns||t1||a||r1", reminderMeta("t1", "other")))
		require.ErrorContains(t, err, "does not match expected prefix")
	})

	t.Run("a job with other metadata is an error", func(t *testing.T) {
		t.Parallel()
		data, err := anypb.New(wrapperspb.String("bad"))
		require.NoError(t, err)
		_, err = list(t, &api.NamedJob{Name: "dapr/jobs/x", Job: &api.Job{Metadata: data}})
		require.ErrorContains(t, err, "failed to unmarshal job metadata")
	})
}

// A bulk delete works on a key prefix. Unless the prefix ends with the
// separator, a delete for app "app" or actor "a" also deletes the jobs of
// "app2" or "a2".
func TestBulkDeletePrefix(t *testing.T) {
	t.Parallel()

	var got []string
	s := newAPIServer(&fakeCron{deletePrefixes: func(prefixes ...string) error {
		got = append(got, prefixes...)
		return nil
	}})

	for _, req := range []*schedulerv1pb.DeleteByMetadataRequest{
		{Metadata: jobMeta("app")},
		{Metadata: reminderMeta("t1", "a")},
		{Metadata: reminderMeta("t1", "a"), IdPrefixMatch: new(false)},
		{Metadata: reminderMeta("t1", "a::"), IdPrefixMatch: new(true)},
	} {
		_, err := s.DeleteByMetadata(t.Context(), req)
		require.NoError(t, err)
	}
	_, err := s.DeleteByNamePrefix(t.Context(), &schedulerv1pb.DeleteByNamePrefixRequest{
		Metadata: reminderMeta("t1", "a"), NamePrefix: "timer-",
	})
	require.NoError(t, err)

	assert.Equal(t, []string{
		"app||ns||app||",
		"actorreminder||ns||t1||a||",
		"actorreminder||ns||t1||a||",
		"actorreminder||ns||t1||a::",
		"actorreminder||ns||t1||a||timer-",
	}, got)
}

func TestBulkDeleteErrors(t *testing.T) {
	t.Parallel()

	delErr := errors.New("etcd is down")
	s := newAPIServer(&fakeCron{deletePrefixes: func(...string) error { return delErr }})
	_, err := s.DeleteByMetadata(t.Context(), &schedulerv1pb.DeleteByMetadataRequest{Metadata: jobMeta("app")})
	require.ErrorIs(t, err, delErr)
	_, err = s.DeleteByNamePrefix(t.Context(), &schedulerv1pb.DeleteByNamePrefixRequest{Metadata: jobMeta("app")})
	require.ErrorIs(t, err, delErr)

	// With no target there is no safe prefix. The cron must not be called.
	s = newAPIServer(new(fakeCron))
	noTarget := &schedulerv1pb.JobMetadata{Namespace: "ns", AppId: "app"}
	_, err = s.DeleteByMetadata(t.Context(), &schedulerv1pb.DeleteByMetadataRequest{Metadata: noTarget})
	require.Error(t, err)
	_, err = s.DeleteByNamePrefix(t.Context(), &schedulerv1pb.DeleteByNamePrefixRequest{Metadata: noTarget})
	require.Error(t, err)
}
