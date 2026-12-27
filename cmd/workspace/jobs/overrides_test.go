package jobs

import (
	"testing"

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

	job.JobId = new(int64(2))
	assert.ErrorContains(t, expandJob(t.Context(), client, job), "without settings")
	job.Settings = nil
	assert.ErrorContains(t, expandJob(t.Context(), client, job), "job_id and settings")
}
