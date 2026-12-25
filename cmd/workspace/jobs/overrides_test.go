package jobs

import (
	"io"
	"testing"

	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/sdkgo"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	jobsv2 "github.com/databricks/sdk-go/jobs/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The default test server pages only tasks. The other arrays can also span
// pages, and settings such as the name may change between list and get.
func TestExpandJob(t *testing.T) {
	server := testserver.New(t)
	server.Handle("GET", "/api/2.2/jobs/get", func(req testserver.Request) any {
		query := req.URL.Query()
		if query.Get("job_id") == "2" {
			return jobsv2.GetJobResponse{}
		}
		key := "first"
		var next *string
		if query.Get("page_token") == "" {
			next = new("second")
		} else {
			key = query.Get("page_token")
		}
		return jobsv2.GetJobResponse{
			NextPageToken: next,
			Settings: &jobsv2.JobSettings{
				Name:         new("changed"),
				JobClusters:  []jobsv2.JobCluster{{JobClusterKey: &key}},
				Parameters:   []jobsv2.JobLevelParameter{{Name: &key}},
				Environments: []jobsv2.JobEnvironment{{EnvironmentKey: &key}},
			},
		}
	})
	w, err := databricks.NewWorkspaceClient(&databricks.Config{
		Host:  server.URL,
		Token: "test-token",
	})
	require.NoError(t, err)
	client, err := sdkgo.NewClient(t.Context(), w.Config, jobsv2.NewClient)
	require.NoError(t, err)

	job := &jobsv2.BaseJob{
		JobId:    new(int64(1)),
		HasMore:  new(true),
		Settings: &jobsv2.JobSettings{Name: new("listed")},
	}
	require.NoError(t, expandJob(t.Context(), client, job))
	assert.Equal(t, new("listed"), job.Settings.Name)
	assert.Equal(t, []jobsv2.JobCluster{
		{JobClusterKey: new("first")}, {JobClusterKey: new("second")},
	}, job.Settings.JobClusters)
	assert.Equal(t, []jobsv2.JobLevelParameter{
		{Name: new("first")}, {Name: new("second")},
	}, job.Settings.Parameters)
	assert.Equal(t, []jobsv2.JobEnvironment{
		{EnvironmentKey: new("first")}, {EnvironmentKey: new("second")},
	}, job.Settings.Environments)
	assert.Equal(t, new(false), job.HasMore)

	job.JobId = new(int64(2))
	job.HasMore = new(true)
	assert.ErrorContains(t, expandJob(t.Context(), client, job), "without settings")
	job.Settings = nil
	assert.ErrorContains(t, expandJob(t.Context(), client, job), "job_id and settings")
}

// The default test server does not paginate runs/get.
func TestExpandRun(t *testing.T) {
	server := testserver.New(t)
	server.Handle("GET", "/api/2.2/jobs/runs/get", func(req testserver.Request) any {
		query := req.URL.Query()
		assert.Equal(t, "42", query.Get("run_id"))
		key := "first"
		id := int64(1)
		var next *string
		if token := query.Get("page_token"); token == "" {
			next = new("second")
		} else {
			assert.Equal(t, "second", token)
			key = token
			id = 2
		}
		return jobsv2.GetRunResponse{
			NextPageToken: next,
			Tasks:         []jobsv2.RunTask{{TaskKey: &key}},
			JobClusters:   []jobsv2.JobCluster{{JobClusterKey: &key}},
			JobParameters: []jobsv2.Run_JobLevelParameters{{Name: &key}},
			RepairHistory: []jobsv2.Repair{{Id: &id}},
		}
	})
	w, err := databricks.NewWorkspaceClient(&databricks.Config{
		Host:  server.URL,
		Token: "test-token",
	})
	require.NoError(t, err)
	client, err := sdkgo.NewClient(t.Context(), w.Config, jobsv2.NewClient)
	require.NoError(t, err)

	run := &jobsv2.BaseRun{RunId: new(int64(42)), HasMore: new(true)}
	require.NoError(t, expandRun(t.Context(), client, run))
	assert.Equal(t, []jobsv2.RunTask{
		{TaskKey: new("first")}, {TaskKey: new("second")},
	}, run.Tasks)
	assert.Equal(t, []jobsv2.JobCluster{
		{JobClusterKey: new("first")}, {JobClusterKey: new("second")},
	}, run.JobClusters)
	assert.Equal(t, []jobsv2.Run_JobLevelParameters{
		{Name: new("first")}, {Name: new("second")},
	}, run.JobParameters)
	assert.Equal(t, []jobsv2.Repair{
		{Id: new(int64(1))}, {Id: new(int64(2))},
	}, run.RepairHistory)
	assert.Equal(t, new(false), run.HasMore)

	run = &jobsv2.BaseRun{HasMore: new(true)}
	assert.ErrorContains(t, expandRun(t.Context(), client, run), "without run_id")
}

// Expansion bypasses the generated RunE that normally binds the state filters.
func TestExpandedListRunsFilters(t *testing.T) {
	server := testserver.New(t)
	var queries []string
	server.Handle("GET", "/api/2.2/jobs/runs/list", func(req testserver.Request) any {
		queries = append(queries, req.URL.Query().Encode())
		return jobsv2.ListRunsResponse{}
	})
	w, err := databricks.NewWorkspaceClient(&databricks.Config{
		Host:          server.URL,
		Token:         "test-token",
		HTTPTransport: server.RoundTripper(),
	})
	require.NoError(t, err)
	ctx := cmdctx.SetWorkspaceClient(t.Context(), w)
	testIO := cmdio.NewTestIOWith(nil, io.Discard, io.Discard, cmdio.TestOptions{})
	cmd := newListRunsModular()
	cmd.SetContext(cmdio.InContext(ctx, testIO))
	require.NoError(t, cmd.ParseFlags([]string{
		"--expand-tasks", "--active-only", "--completed-only=false", "--page-size", "5",
	}))
	require.NoError(t, cmd.RunE(cmd, nil))
	assert.Equal(t, []string{"active_only=true&expand_tasks=true&limit=5"}, queries)

	require.NoError(t, cmd.Flags().Set("completed-only", "true"))
	assert.EqualError(t, cmd.RunE(cmd, nil),
		"--active-only and --completed-only cannot both be true")
	assert.Len(t, queries, 1)
}
