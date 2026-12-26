package dresources

import (
	"context"
	"strconv"
	"testing"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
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
	// staleLists is the number of pipeline list requests answered with no pipelines, as a list that
	// does not yet show a pipeline just created.
	staleLists int
	// landsLate applies the first failed job create on the first job list request, after the list
	// is answered: the backend was still working when the gateway timed out.
	landsLate bool
	pending   *testserver.Request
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
			} else if s.landsLate && s.pending == nil {
				s.pending = &req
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
	server.Handle("GET", "/api/2.0/pipelines", func(req testserver.Request) any {
		if s.staleLists > 0 {
			s.staleLists--
			return pipelines.ListPipelinesResponse{} //nolint:exhaustruct // an empty list
		}
		return req.Workspace.PipelineList(req)
	})
	server.Handle("GET", "/api/2.2/jobs/list", func(req testserver.Request) any {
		resp := req.Workspace.JobsList(req)
		if s.pending != nil {
			req.Workspace.JobsCreate(*s.pending)
			s.pending = nil
		}
		return resp
	})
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

// jobsAdapter and pipelinesAdapter create as a deploy does, through Adapter.Create, which runs
// recovery.
func jobsAdapter(t *testing.T, client *databricks.WorkspaceClient) *Adapter {
	t.Helper()
	adapter, err := NewAdapter(SupportedResources["jobs"], "jobs", client)
	require.NoError(t, err)
	return adapter
}

func pipelinesAdapter(t *testing.T, client *databricks.WorkspaceClient) *Adapter {
	t.Helper()
	adapter, err := NewAdapter(SupportedResources["pipelines"], "pipelines", client)
	require.NoError(t, err)
	return adapter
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

// TestJobCreateRecoveryRepeatsOnce: a job create is repeated at most once, since each repeat after
// a lookup that misses the job may make one more.
func TestJobCreateRecoveryRepeatsOnce(t *testing.T) {
	s := &stampedCreateServer{failCount: 3}
	_, _, err := jobsAdapter(t, s.client(t)).Create(recoveryContext(t, []string{"etl"}, nil), stampedJob("etl", testDeploymentID, testVersionID))
	requireStatus(t, err, 504)
	assert.Equal(t, 2, s.creates)
}

// TestJobCreateRecoveryLooksAgainBeforeRepeating: the first create lands just after the first
// lookup missed it. The lookup after the pause finds it, so the create is not repeated.
func TestJobCreateRecoveryLooksAgainBeforeRepeating(t *testing.T) {
	s := &stampedCreateServer{failCount: 1, landsLate: true}
	client := s.client(t)
	_, _, err := jobsAdapter(t, client).Create(recoveryContext(t, []string{"etl"}, nil), stampedJob("etl", testDeploymentID, testVersionID))
	require.NoError(t, err)
	assert.Equal(t, 1, s.creates)
	assert.Len(t, listJobIDs(t, client, "etl"), 1)
}

// TestJobCreateRecoveryIgnoresOtherDeployments covers jobs with the name that this deploy did not
// create: one from another bundle (a clone of the same source has another deployment id) and one
// from an earlier deploy of this bundle. Neither is taken; the create is repeated.
func TestJobCreateRecoveryIgnoresOtherDeployments(t *testing.T) {
	s := &stampedCreateServer{failCount: 0}
	client := s.client(t)
	ctx := recoveryContext(t, []string{"etl"}, nil)
	r := jobsAdapter(t, client)
	cloneID, _, err := r.Create(ctx, stampedJob("etl", "2002", testVersionID))
	require.NoError(t, err)
	earlierID, _, err := r.Create(ctx, stampedJob("etl", testDeploymentID, "6"))
	require.NoError(t, err)

	s.failCount, s.creates = 1, 0
	id, _, err := r.Create(ctx, stampedJob("etl", testDeploymentID, testVersionID))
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
			_, _, err := jobsAdapter(t, s.client(t)).Create(tc.ctx(t), tc.settings)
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

// TestPipelineCreateRecoveryIgnoresOtherDeployments: a pipeline named like ours from another
// bundle is not taken. Two pipelines can only share a name with allow_duplicate_names. The name
// filter's _ wildcard also selects a pipeline with another name, which is skipped.
func TestPipelineCreateRecoveryIgnoresOtherDeployments(t *testing.T) {
	s := &stampedCreateServer{failCount: 0}
	client := s.client(t)
	ctx := recoveryContext(t, nil, []string{"ingest_raw"})
	r := pipelinesAdapter(t, client)
	clone := stampedPipeline("ingest_raw", "2002", testVersionID)
	clone.AllowDuplicateNames = true
	cloneID, _, err := r.Create(ctx, clone)
	require.NoError(t, err)
	_, _, err = r.Create(ctx, stampedPipeline("ingestXraw", testDeploymentID, testVersionID))
	require.NoError(t, err)

	s.failCount, s.creates = 1, 0
	ours := stampedPipeline("ingest_raw", testDeploymentID, testVersionID)
	ours.AllowDuplicateNames = true
	id, _, err := r.Create(ctx, ours)
	require.NoError(t, err)
	assert.Equal(t, 2, s.creates)
	assert.NotEqual(t, cloneID, id)
	assert.Len(t, listPipelineIDs(t, client, "ingest_raw"), 3)
}

// TestPipelineCreateRecoveryAfterNameCollision: the first request created the pipeline but the
// list does not show it yet, so the repeat is rejected because the name is taken; the next lookup
// finds the pipeline, and no second one is created.
func TestPipelineCreateRecoveryAfterNameCollision(t *testing.T) {
	s := &stampedCreateServer{failCount: 1, applied: true, staleLists: 1}
	client := s.client(t)
	ctx := recoveryContext(t, nil, []string{"ingest_raw"})
	id, _, err := pipelinesAdapter(t, client).Create(ctx, stampedPipeline("ingest_raw", testDeploymentID, testVersionID))
	require.NoError(t, err)
	assert.Equal(t, 2, s.creates)
	assert.Equal(t, []string{id}, listPipelineIDs(t, client, "ingest_raw"))
}

func TestPipelineCreateRecoveryOfQuotedName(t *testing.T) {
	s := &stampedCreateServer{failCount: 1, applied: true}
	client := s.client(t)
	ctx := recoveryContext(t, nil, []string{"it's"})
	id, _, err := pipelinesAdapter(t, client).Create(ctx, stampedPipeline("it's", testDeploymentID, testVersionID))
	require.NoError(t, err)
	assert.Equal(t, 1, s.creates)
	assert.Equal(t, []string{id}, listPipelineIDs(t, client, "it's"))
}

func TestPipelineCreateNotRecoveredForWildcardName(t *testing.T) {
	for _, name := range []string{"100%", `a\b`} {
		t.Run(name, func(t *testing.T) {
			s := &stampedCreateServer{failCount: 1, applied: true}
			ctx := recoveryContext(t, nil, []string{name})
			_, _, err := pipelinesAdapter(t, s.client(t)).Create(ctx, stampedPipeline(name, testDeploymentID, testVersionID))
			requireStatus(t, err, 504)
			assert.Equal(t, 1, s.creates)
		})
	}
}

func TestPipelineNameFilter(t *testing.T) {
	filter, ok := pipelineNameFilter("it's_ok")
	assert.True(t, ok)
	assert.Equal(t, "name LIKE 'it''s_ok'", filter)
	_, ok = pipelineNameFilter("100%")
	assert.False(t, ok)
}

// TestJobCreateRecoveryMatchesFromList: a listed job whose settings carry the deployment is matched
// without reading it.
func TestJobCreateRecoveryMatchesFromList(t *testing.T) {
	gets := 0
	server := testserver.New(t)
	server.Handle("POST", "/api/2.2/jobs/create", func(req testserver.Request) any {
		req.Workspace.JobsCreate(req)
		return featureTimeout
	})
	server.Handle("GET", "/api/2.2/jobs/get", func(req testserver.Request) any {
		gets++
		return req.Workspace.JobsGet(req)
	})
	testserver.AddDefaultHandlers(server)
	client, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "testtoken"})
	require.NoError(t, err)
	_, _, err = jobsAdapter(t, client).Create(recoveryContext(t, []string{"etl"}, nil), stampedJob("etl", testDeploymentID, testVersionID))
	require.NoError(t, err)
	assert.Equal(t, 0, gets)
}

func TestFindStampedRejectsAmbiguousMatch(t *testing.T) {
	want := deploymentStamp{deploymentID: testDeploymentID, versionID: testVersionID}
	a, b := &want, &want
	_, err := findStamped([]*deploymentStamp{a, b}, func(s *deploymentStamp) deploymentStamp { return *s }, want)
	assert.ErrorIs(t, err, errAmbiguousDeployment)
}

func TestPipelineCreateRecoveryWithDuplicateNamesRepeatsOnce(t *testing.T) {
	s := &stampedCreateServer{failCount: 3}
	config := stampedPipeline("ingest_raw", testDeploymentID, testVersionID)
	config.AllowDuplicateNames = true
	_, _, err := pipelinesAdapter(t, s.client(t)).Create(recoveryContext(t, nil, []string{"ingest_raw"}), config)
	requireStatus(t, err, 504)
	assert.Equal(t, 2, s.creates)
}

// listedLookupServer answers the job and pipeline list requests with listed, and their get
// requests from gets by id, where a nil entry is a 404.
func listedLookupServer(t *testing.T, jobsListed []jobs.BaseJob, jobGets map[int64]*jobs.Job, pipelinesListed []pipelines.PipelineStateInfo, pipelineGets map[string]*pipelines.GetPipelineResponse) *databricks.WorkspaceClient {
	server := testserver.New(t)
	notFound := testserver.Response{StatusCode: 404, Body: map[string]string{"error_code": "RESOURCE_DOES_NOT_EXIST", "message": "gone"}}
	server.Handle("GET", "/api/2.2/jobs/list", func(testserver.Request) any {
		return jobs.ListJobsResponse{Jobs: jobsListed} //nolint:exhaustruct // a single page
	})
	server.Handle("GET", "/api/2.2/jobs/get", func(req testserver.Request) any {
		id, err := strconv.ParseInt(req.URL.Query().Get("job_id"), 10, 64)
		require.NoError(t, err)
		if job := jobGets[id]; job != nil {
			return job
		}
		return notFound
	})
	server.Handle("GET", "/api/2.0/pipelines", func(testserver.Request) any {
		return pipelines.ListPipelinesResponse{Statuses: pipelinesListed} //nolint:exhaustruct // a single page
	})
	server.Handle("GET", "/api/2.0/pipelines/{pipeline_id}", func(req testserver.Request) any {
		if p := pipelineGets[req.Vars["pipeline_id"]]; p != nil {
			return p
		}
		return notFound
	})
	testserver.AddDefaultHandlers(server)
	client, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "testtoken"})
	require.NoError(t, err)
	return client
}

// TestFindStampedJobReadsJobsTheListLeavesUnstamped: a listed job without settings is read for its
// stamp, and one that is gone by then is skipped.
func TestFindStampedJobReadsJobsTheListLeavesUnstamped(t *testing.T) {
	stamp := deploymentStamp{deploymentID: testDeploymentID, versionID: testVersionID}
	client := listedLookupServer(t,
		[]jobs.BaseJob{{JobId: 1}, {JobId: 2}}, //nolint:exhaustruct // the list leaves settings out
		map[int64]*jobs.Job{2: {JobId: 2, Settings: stampedJob("etl", testDeploymentID, testVersionID)}}, //nolint:exhaustruct // only what the lookup reads
		nil, nil)
	found, err := (&ResourceJob{}).New(client).findStampedJob(t.Context(), "etl", stamp)
	require.NoError(t, err)
	assert.Equal(t, int64(2), found)
}

// TestFindStampedPipelineSkipsGoneAndRenamed: of the listed pipelines with the name, one is gone
// and one was renamed by the time it is read, so only the third is taken.
func TestFindStampedPipelineSkipsGoneAndRenamed(t *testing.T) {
	stamp := deploymentStamp{deploymentID: testDeploymentID, versionID: testVersionID}
	spec := func(name string) *pipelines.PipelineSpec {
		return &pipelines.PipelineSpec{Name: name, Deployment: stampedPipeline(name, testDeploymentID, testVersionID).Deployment} //nolint:exhaustruct // only what the lookup reads
	}
	listed := []pipelines.PipelineStateInfo{{PipelineId: "gone", Name: "ingest"}, {PipelineId: "renamed", Name: "ingest"}, {PipelineId: "ours", Name: "ingest"}} //nolint:exhaustruct // only what the lookup reads
	gets := map[string]*pipelines.GetPipelineResponse{
		"renamed": {PipelineId: "renamed", Spec: spec("ingest-old")}, //nolint:exhaustruct // only what the lookup reads
		"ours":    {PipelineId: "ours", Spec: spec("ingest")},        //nolint:exhaustruct // only what the lookup reads
	}
	r := (&ResourcePipeline{}).New(listedLookupServer(t, nil, nil, listed, gets))
	found, err := r.findStampedPipeline(t.Context(), "ingest", "name LIKE 'ingest'", stamp)
	require.NoError(t, err)
	assert.Equal(t, "ours", found)

	// Without the third, nothing is found.
	r = (&ResourcePipeline{}).New(listedLookupServer(t, nil, nil, listed[:2], gets))
	_, err = r.findStampedPipeline(t.Context(), "ingest", "name LIKE 'ingest'", stamp)
	assert.ErrorIs(t, err, apierr.ErrNotFound)
}
