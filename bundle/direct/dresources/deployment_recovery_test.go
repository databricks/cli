package dresources

import (
	"context"
	"testing"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/databricks/databricks-sdk-go/service/pipelines"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// stampedCreateServer is a test server whose job and pipeline create requests fail with an empty
// 504, as the gateway's timeouts do: the first failCount of them, after the fake workspace applied
// them if applied is set.
type stampedCreateServer struct {
	failCount int
	applied   bool
	creates   int
}

func (s *stampedCreateServer) client(t *testing.T) *databricks.WorkspaceClient {
	server := testserver.New(t)
	create := func(handler func(testserver.Request) testserver.Response) func(testserver.Request) any {
		return func(req testserver.Request) any {
			s.creates++
			if s.creates > s.failCount {
				return handler(req)
			}
			if s.applied {
				handler(req)
			}
			return featureTimeout
		}
	}
	server.Handle("POST", "/api/2.2/jobs/create", create(func(req testserver.Request) testserver.Response {
		return req.Workspace.JobsCreate(req)
	}))
	server.Handle("POST", "/api/2.0/pipelines", create(func(req testserver.Request) testserver.Response {
		return req.Workspace.PipelineCreate(req)
	}))
	testserver.AddDefaultHandlers(server)
	client, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "testtoken"})
	require.NoError(t, err)
	return client
}

const (
	testDeploymentID = "1001"
	testVersionID    = "7"
)

func stampedJob(name, deploymentID, versionID string) *jobs.JobSettings {
	return &jobs.JobSettings{
		Name: name,
		Deployment: &jobs.JobDeployment{
			Kind:         jobs.JobDeploymentKindBundle,
			DeploymentId: deploymentID,
			VersionId:    versionID,
		},
	}
}

func stampedPipeline(name, deploymentID, versionID string) *PipelineState {
	return &PipelineState{
		Name: name,
		Deployment: &pipelines.PipelineDeployment{
			Kind:         pipelines.DeploymentKindBundle,
			DeploymentId: deploymentID,
			VersionId:    versionID,
		},
	}
}

// recoveryContext is a deploy's context for create recovery: fast retries, and the given jobs and
// pipelines in the plan.
func recoveryContext(t *testing.T, jobNames, pipelineNames []string) context.Context {
	ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
	names := NewPlannedNames()
	for _, name := range jobNames {
		names.Add("jobs", name, true)
	}
	for _, name := range pipelineNames {
		names.Add("pipelines", name, true)
	}
	return WithPlannedNames(ctx, names)
}

func listJobIDs(t *testing.T, client *databricks.WorkspaceClient, name string) []int64 {
	all, err := client.Jobs.ListAll(t.Context(), jobs.ListJobsRequest{Name: name})
	require.NoError(t, err)
	var ids []int64
	for _, j := range all {
		ids = append(ids, j.JobId)
	}
	return ids
}

func TestJobCreateRecovery(t *testing.T) {
	for _, tc := range []struct {
		name    string
		applied bool
		// creates is the number of create requests DoCreate sends.
		creates int
	}{
		{
			name:    "applied",
			applied: true,
			creates: 1,
		},
		{
			name:    "not_applied",
			applied: false,
			creates: 2,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &stampedCreateServer{failCount: 1, applied: tc.applied}
			client := s.client(t)
			ctx := recoveryContext(t, []string{"etl"}, nil)
			id, _, err := (&ResourceJob{}).New(client).DoCreate(ctx, stampedJob("etl", testDeploymentID, testVersionID))
			require.NoError(t, err)
			assert.Equal(t, tc.creates, s.creates)
			ids := listJobIDs(t, client, "etl")
			require.Len(t, ids, 1)
			assert.Equal(t, ids[0], mustParseJobID(t, id))
		})
	}
}

func mustParseJobID(t *testing.T, id string) int64 {
	n, err := parseJobID(id)
	require.NoError(t, err)
	return n
}

// TestJobCreateRecoveryIgnoresOtherDeployments covers jobs with the name that this deploy did not
// create: one from another bundle (a clone of the same source has another deployment id) and one
// from an earlier deploy of this bundle. Neither is taken; the create is repeated.
func TestJobCreateRecoveryIgnoresOtherDeployments(t *testing.T) {
	s := &stampedCreateServer{failCount: 0}
	client := s.client(t)
	ctx := recoveryContext(t, []string{"etl"}, nil)
	r := (&ResourceJob{}).New(client)
	cloneID, _, err := r.DoCreate(ctx, stampedJob("etl", "2002", testVersionID))
	require.NoError(t, err)
	earlierID, _, err := r.DoCreate(ctx, stampedJob("etl", testDeploymentID, "6"))
	require.NoError(t, err)

	s.failCount, s.creates = 1, 0
	id, _, err := r.DoCreate(ctx, stampedJob("etl", testDeploymentID, testVersionID))
	require.NoError(t, err)
	assert.Equal(t, 2, s.creates)
	assert.NotEqual(t, cloneID, id)
	assert.NotEqual(t, earlierID, id)
	assert.Len(t, listJobIDs(t, client, "etl"), 3)
}

func TestJobCreateNotRecovered(t *testing.T) {
	for _, tc := range []struct {
		name     string
		settings *jobs.JobSettings
		ctx      func(t *testing.T) context.Context
	}{
		{
			name:     "without_dms",
			settings: &jobs.JobSettings{Name: "etl"},
			ctx:      func(t *testing.T) context.Context { return recoveryContext(t, []string{"etl"}, nil) },
		},
		{
			name:     "name_shared_in_plan",
			settings: stampedJob("etl", testDeploymentID, testVersionID),
			ctx:      func(t *testing.T) context.Context { return recoveryContext(t, []string{"etl", "etl"}, nil) },
		},
		{
			name:     "name_unresolved_in_plan",
			settings: stampedJob("etl", testDeploymentID, testVersionID),
			ctx: func(t *testing.T) context.Context {
				names := NewPlannedNames()
				names.Add("jobs", "etl", true)
				names.Add("jobs", "", false)
				return WithPlannedNames(env.Set(t.Context(), retry.IntervalMsVariable, "1"), names)
			},
		},
		{
			name:     "no_plan",
			settings: stampedJob("etl", testDeploymentID, testVersionID),
			ctx:      func(t *testing.T) context.Context { return env.Set(t.Context(), retry.IntervalMsVariable, "1") },
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &stampedCreateServer{failCount: 1, applied: true}
			_, _, err := (&ResourceJob{}).New(s.client(t)).DoCreate(tc.ctx(t), tc.settings)
			requireStatus(t, err, 504)
			assert.Equal(t, 1, s.creates)
		})
	}
}

func listPipelineIDs(t *testing.T, client *databricks.WorkspaceClient, name string) []string {
	filter, ok := pipelineNameFilter(name)
	require.True(t, ok)
	all, err := client.Pipelines.ListPipelinesAll(t.Context(), pipelines.ListPipelinesRequest{Filter: filter})
	require.NoError(t, err)
	var ids []string
	for _, p := range all {
		ids = append(ids, p.PipelineId)
	}
	return ids
}

func TestPipelineCreateRecovery(t *testing.T) {
	for _, tc := range []struct {
		name    string
		applied bool
		creates int
	}{
		{
			name:    "applied",
			applied: true,
			creates: 1,
		},
		{
			name:    "not_applied",
			applied: false,
			creates: 2,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &stampedCreateServer{failCount: 1, applied: tc.applied}
			client := s.client(t)
			ctx := recoveryContext(t, nil, []string{"ingest_raw"})
			id, _, err := (&ResourcePipeline{}).New(client).DoCreate(ctx, stampedPipeline("ingest_raw", testDeploymentID, testVersionID))
			require.NoError(t, err)
			assert.Equal(t, tc.creates, s.creates)
			assert.Equal(t, []string{id}, listPipelineIDs(t, client, "ingest_raw"))
		})
	}
}

// TestPipelineCreateRecoveryIgnoresOtherDeployments: a pipeline named like ours from another
// bundle is not taken. The name filter's _ wildcard also selects a pipeline with another name,
// which is skipped.
func TestPipelineCreateRecoveryIgnoresOtherDeployments(t *testing.T) {
	s := &stampedCreateServer{failCount: 0}
	client := s.client(t)
	ctx := recoveryContext(t, nil, []string{"ingest_raw"})
	r := (&ResourcePipeline{}).New(client)
	cloneID, _, err := r.DoCreate(ctx, stampedPipeline("ingest_raw", "2002", testVersionID))
	require.NoError(t, err)
	_, _, err = r.DoCreate(ctx, stampedPipeline("ingestXraw", testDeploymentID, testVersionID))
	require.NoError(t, err)

	s.failCount, s.creates = 1, 0
	id, _, err := r.DoCreate(ctx, stampedPipeline("ingest_raw", testDeploymentID, testVersionID))
	require.NoError(t, err)
	assert.Equal(t, 2, s.creates)
	assert.NotEqual(t, cloneID, id)
	assert.Len(t, listPipelineIDs(t, client, "ingest_raw"), 3)
}

func TestPipelineCreateNotRecoveredForQuotedName(t *testing.T) {
	s := &stampedCreateServer{failCount: 1, applied: true}
	ctx := recoveryContext(t, nil, []string{"it's"})
	_, _, err := (&ResourcePipeline{}).New(s.client(t)).DoCreate(ctx, stampedPipeline("it's", testDeploymentID, testVersionID))
	requireStatus(t, err, 504)
	assert.Equal(t, 1, s.creates)
}

func TestFindStampedRejectsAmbiguousMatch(t *testing.T) {
	want := deploymentStamp{deploymentID: testDeploymentID, versionID: testVersionID}
	a, b := &want, &want
	_, err := findStamped([]*deploymentStamp{a, b}, func(s *deploymentStamp) deploymentStamp { return *s }, want)
	assert.ErrorIs(t, err, errAmbiguousDeployment)
}
