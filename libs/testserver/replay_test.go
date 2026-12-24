package testserver

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const replayToken = UserNameTokenPrefix + "replay"

func newReplayServer(t *testing.T) *Server {
	s := NewInMemory(t)
	AddDefaultHandlers(s)
	s.RecordWorkspaces()
	return s
}

type replayClient struct {
	t      *testing.T
	server *Server
	client *http.Client
	// snapshots holds the workspace's snapshot after each request.
	snapshots []string
}

// call sends a request and returns the decoded JSON response. Later requests carry ids from
// earlier answers, as a deploy's do, so a replay that minted other ids would fail them.
func (c *replayClient) call(method, path, body string) map[string]any {
	req, err := http.NewRequestWithContext(c.t.Context(), method, c.server.URL+path, strings.NewReader(body))
	require.NoError(c.t, err)
	req.Header.Set("Authorization", "Bearer "+replayToken)
	resp, err := c.client.Do(req)
	require.NoError(c.t, err)
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	require.NoError(c.t, err)
	require.Less(c.t, resp.StatusCode, 300, "%s %s: %s", method, path, data)
	c.snapshots = append(c.snapshots, c.workspace().Snapshot())
	out := map[string]any{}
	if len(data) > 0 {
		dec := json.NewDecoder(strings.NewReader(string(data)))
		dec.UseNumber()
		require.NoError(c.t, dec.Decode(&out), "%s %s: %s", method, path, data)
	}
	return out
}

func (c *replayClient) workspace() *FakeWorkspace {
	return c.server.getWorkspaceForToken(replayToken)
}

// deploySomeResources creates resources with multi-step lifecycles: a job with permissions and a
// run, a cluster that reaches RUNNING after GETs, a UC schema with grants, a pipeline with an
// update, an app with a deployment, a workspace directory and a dashboard.
func deploySomeResources(t *testing.T, s *Server) *replayClient {
	c := &replayClient{t: t, server: s, client: &http.Client{Transport: s.RoundTripper()}}
	c.call("GET", "/api/2.0/preview/scim/v2/Me", "")
	c.call("POST", "/api/2.0/workspace/mkdirs", `{"path": "/Workspace/Users/tester@databricks.com/.bundle/replay"}`)
	c.call("GET", "/api/2.0/workspace/get-status?path=/Workspace/Users/tester@databricks.com/.bundle/replay", "")

	job := c.call("POST", "/api/2.2/jobs/create", `{"name": "replay-job", "tasks": [{"task_key": "t", "spark_python_task": {"python_file": "/x.py"}}]}`)
	jobID := fmt.Sprint(job["job_id"])
	c.call("PUT", "/api/2.0/permissions/jobs/"+jobID, `{"access_control_list": [{"user_name": "tester@databricks.com", "permission_level": "IS_OWNER"}, {"group_name": "users", "permission_level": "CAN_VIEW"}]}`)
	c.call("GET", "/api/2.0/permissions/jobs/"+jobID, "")

	cluster := c.call("POST", "/api/2.1/clusters/create", `{"cluster_name": "replay", "spark_version": "15.4.x-scala2.12", "num_workers": 1}`)
	clusterID := fmt.Sprint(cluster["cluster_id"])
	for range 3 {
		c.call("GET", "/api/2.1/clusters/get?cluster_id="+clusterID, "")
	}

	c.call("POST", "/api/2.1/unity-catalog/schemas", `{"catalog_name": "main", "name": "replay"}`)
	c.call("PATCH", "/api/2.1/unity-catalog/permissions/schema/main.replay", `{"changes": [{"principal": "users", "add": ["USE_SCHEMA"]}]}`)
	c.call("GET", "/api/2.1/unity-catalog/permissions/schema/main.replay", "")

	pipeline := c.call("POST", "/api/2.0/pipelines", `{"name": "replay-pipeline", "catalog": "main", "schema": "replay", "libraries": [{"file": {"path": "/x.py"}}]}`)
	pipelineID := fmt.Sprint(pipeline["pipeline_id"])
	c.call("GET", "/api/2.0/pipelines/"+pipelineID, "")
	c.call("POST", "/api/2.0/pipelines/"+pipelineID+"/updates", `{}`)
	c.call("GET", "/api/2.0/pipelines/"+pipelineID, "")

	c.call("POST", "/api/2.0/apps", `{"name": "replay-app"}`)
	c.call("GET", "/api/2.0/apps/replay-app", "")
	c.call("POST", "/api/2.0/apps/replay-app/deployments", `{"source_code_path": "/Workspace/Users/tester@databricks.com/.bundle/replay"}`)
	c.call("GET", "/api/2.0/apps/replay-app", "")

	c.call("POST", "/api/2.0/lakeview/dashboards", `{"display_name": "replay", "parent_path": "/Workspace/Users/tester@databricks.com/.bundle/replay", "serialized_dashboard": "{}"}`)

	run := c.call("POST", "/api/2.2/jobs/run-now", `{"job_id": `+jobID+`}`)
	c.call("GET", "/api/2.2/jobs/runs/get?run_id="+fmt.Sprint(run["run_id"]), "")
	// More runs than a small Go map holds, as only a bigger one is iterated in random order: the
	// list must still answer in the order the recording has.
	for range 9 {
		c.call("POST", "/api/2.2/jobs/run-now", `{"job_id": `+jobID+`}`)
	}
	c.call("GET", "/api/2.2/jobs/runs/list", "")
	return c
}

func TestReplayRebuildsWorkspace(t *testing.T) {
	c := deploySomeResources(t, newReplayServer(t))
	rec := c.workspace().Recording()
	require.Len(t, rec.Requests, len(c.snapshots))
	for i, r := range rec.Requests {
		assert.Equal(t, i+1, r.Seq)
	}

	require.NoError(t, VerifyReplay(t.Context(), newReplayServer(t), rec, c.workspace().Snapshot()))
}

func TestReplayPrefix(t *testing.T) {
	c := deploySomeResources(t, newReplayServer(t))
	rec := c.workspace().Recording()
	for k := 1; k <= len(rec.Requests); k++ {
		ws, err := newReplayServer(t).Replay(t.Context(), rec, k)
		require.NoError(t, err, "k=%d", k)
		require.NoError(t, diffSnapshots(c.snapshots[k-1], ws.Snapshot()), "k=%d", k)
		assert.Len(t, ws.Recording().Requests, k)
	}
}

// TestReplayDetectsOtherIDs checks that the self-check catches a replay that mints other ids, as
// one with the wall clock would.
func TestReplayDetectsOtherIDs(t *testing.T) {
	c := deploySomeResources(t, newReplayServer(t))
	rec := c.workspace().Recording()
	rec.Seed++

	err := VerifyReplay(t.Context(), newReplayServer(t), rec, c.workspace().Snapshot())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "replay: request 4, POST /api/2.2/jobs/create: answered 200")
}

func TestUnrecordedWorkspaceHasNoRecording(t *testing.T) {
	s := NewInMemory(t)
	AddDefaultHandlers(s)
	c := &replayClient{t: t, server: s, client: &http.Client{Transport: s.RoundTripper()}}
	c.call("POST", "/api/2.2/jobs/create", `{"name": "job"}`)
	assert.Empty(t, c.workspace().Recording().Requests)
}
