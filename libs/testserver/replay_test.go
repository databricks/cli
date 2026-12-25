package testserver

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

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

// call sends a request with the workspace's token and returns the decoded JSON response. Later
// requests carry ids from earlier answers, as a deploy's do, so a replay that minted other ids would
// fail them.
func (c *replayClient) call(method, path, body string) map[string]any {
	header := http.Header{"Authorization": {"Bearer " + replayToken}}
	data := c.send(method, c.server.URL+path, header, body)
	out := map[string]any{}
	if len(data) > 0 {
		dec := json.NewDecoder(strings.NewReader(string(data)))
		dec.UseNumber()
		require.NoError(c.t, dec.Decode(&out), "%s %s: %s", method, path, data)
	}
	return out
}

// send sends a request that must succeed and returns its response body.
func (c *replayClient) send(method, url string, header http.Header, body string) []byte {
	req, err := http.NewRequestWithContext(c.t.Context(), method, url, strings.NewReader(body))
	require.NoError(c.t, err)
	req.Header = header
	resp, err := c.client.Do(req)
	require.NoError(c.t, err)
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	require.NoError(c.t, err)
	require.Less(c.t, resp.StatusCode, 300, "%s %s: %s", method, url, data)
	c.snapshots = append(c.snapshots, c.workspace().Snapshot())
	return data
}

func newReplayClient(t *testing.T, s *Server) *replayClient {
	return &replayClient{t: t, server: s, client: &http.Client{Transport: s.RoundTripper()}}
}

func (c *replayClient) workspace() *FakeWorkspace {
	return c.server.getWorkspaceForToken(replayToken)
}

// deploySomeResources creates resources with multi-step lifecycles: a job with permissions and a
// run, a cluster that reaches RUNNING after GETs, a UC schema with grants, a pipeline with an
// update, an app with a deployment, a workspace directory and a dashboard.
func deploySomeResources(t *testing.T, s *Server) *replayClient {
	c := newReplayClient(t, s)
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
	c.call("PATCH", "/api/2.1/unity-catalog/permissions/schema/main.replay", `{"changes": [{"principal": "users", "add": ["USE_SCHEMA"]}, {"principal": "admins", "add": ["ALL_PRIVILEGES"]}]}`)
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
	// Ten runs, so that map order would almost surely differ between the recording and a replay:
	// the list must still answer in the order the recording has.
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
	c := newReplayClient(t, s)
	c.call("POST", "/api/2.2/jobs/create", `{"name": "job"}`)
	assert.Empty(t, c.workspace().Recording().Requests)
}

// TestReplayConcurrentCreates checks that concurrent requests, which a recorded workspace handles
// one at a time, are recorded in the order they changed it.
func TestReplayConcurrentCreates(t *testing.T) {
	s := newReplayServer(t)
	c := newReplayClient(t, s)
	c.call("GET", "/api/2.0/preview/scim/v2/Me", "")
	var wg sync.WaitGroup
	for i := range 10 {
		wg.Go(func() {
			req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, s.URL+"/api/2.2/jobs/create", strings.NewReader(fmt.Sprintf(`{"name": "job-%d"}`, i)))
			if !assert.NoError(t, err) {
				return
			}
			req.Header.Set("Authorization", "Bearer "+replayToken)
			resp, err := c.client.Do(req)
			if assert.NoError(t, err) {
				resp.Body.Close()
				assert.Equal(t, http.StatusOK, resp.StatusCode)
			}
		})
	}
	wg.Wait()

	rec := c.workspace().Recording()
	require.Len(t, rec.Requests, 11)
	require.NoError(t, VerifyReplay(t.Context(), newReplayServer(t), rec, c.workspace().Snapshot()))
}

// TestRecordingSurvivesHandlerPanic checks that a handler that panics doesn't leave the workspace
// locked for the requests after it.
func TestRecordingSurvivesHandlerPanic(t *testing.T) {
	s := newReplayServer(t)
	s.Handle("POST", "/test/panic", func(Request) any { panic("handler failed") })
	c := newReplayClient(t, s)
	c.call("GET", "/api/2.0/preview/scim/v2/Me", "")

	// The in-memory transport runs the handler in the client's goroutine, so the panic reaches here.
	assert.Panics(t, func() { c.call("POST", "/test/panic", "") })

	done := make(chan struct{})
	go func() {
		defer close(done)
		c.call("POST", "/api/2.2/jobs/create", `{"name": "after-panic"}`)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the request after the panic is still waiting for the workspace")
	}
	requests := c.workspace().Recording().Requests
	require.Len(t, requests, 3)
	assert.Equal(t, "/test/panic", requests[1].Path)
	assert.Equal(t, 0, requests[1].Status)
}

// TestReplayHookClockOffset checks that a request a hook sends is recorded with the hook's clock
// offset, and that a replay, which sets no hooks, sends it again with that offset.
func TestReplayHookClockOffset(t *testing.T) {
	s := newReplayServer(t)
	c := newReplayClient(t, s)
	experiment := c.call("POST", "/api/2.0/mlflow/experiments/create", `{"name": "/Users/tester@databricks.com/hooked"}`)
	hook, err := json.Marshal(map[string]any{
		"pattern":         "POST /api/2.2/jobs/create",
		"times":           1,
		"method":          "POST",
		"path":            "/api/2.0/mlflow/runs/create",
		"body":            fmt.Sprintf(`{"experiment_id": %q}`, experiment["experiment_id"]),
		"clock_offset_ms": -30000,
	})
	require.NoError(t, err)
	c.call("POST", "/__testserver/hook", string(hook))
	c.call("POST", "/api/2.2/jobs/create", `{"name": "triggers-the-hook"}`)

	rec := c.workspace().Recording()
	var uris []string
	for _, r := range rec.Requests {
		uris = append(uris, r.Path)
	}
	// The hook is set on the server, not the workspace, so its own request is not recorded.
	assert.Equal(t, []string{"/api/2.0/mlflow/experiments/create", "/api/2.2/jobs/create", "/api/2.0/mlflow/runs/create"}, uris)
	assert.Equal(t, int64(-30000), rec.Requests[2].ClockOffsetMs)
	require.NoError(t, VerifyReplay(t.Context(), newReplayServer(t), rec, c.workspace().Snapshot()))
}

// TestReplayPresignedUpload checks a multipart upload, whose part goes to the storage host without
// credentials to a presigned URL that an earlier response minted.
func TestReplayPresignedUpload(t *testing.T) {
	s := newReplayServer(t)
	c := newReplayClient(t, s)
	initiated := c.call("POST", "/api/2.0/fs/files/hello.txt?action=initiate-upload&overwrite=false", "")
	token := fmt.Sprint(initiated["multipart_upload"].(map[string]any)["session_token"])
	urls := c.call("POST", "/api/2.0/fs/create-upload-part-urls", fmt.Sprintf(`{"path": "/hello.txt", "session_token": %q, "start_part_number": 1, "count": 1}`, token))
	partURL := fmt.Sprint(urls["upload_part_urls"].([]any)[0].(map[string]any)["url"])
	require.NotContains(t, partURL, s.URL, "the part URL is on the storage host")

	req, err := http.NewRequestWithContext(t.Context(), http.MethodPut, partURL, strings.NewReader("hello"))
	require.NoError(t, err)
	resp, err := c.client.Do(req)
	require.NoError(t, err)
	resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	etag := resp.Header.Get("ETag")
	c.call("POST", "/api/2.0/fs/files/hello.txt?action=complete-upload&upload_type=multipart&session_token="+token,
		fmt.Sprintf(`{"parts": [{"part_number": 1, "etag": %q}]}`, etag))

	rec := c.workspace().Recording()
	require.Len(t, rec.Requests, 4)
	assert.NotEqual(t, WorkspaceHost, rec.Requests[2].Host)
	require.NoError(t, VerifyReplay(t.Context(), newReplayServer(t), rec, c.workspace().Snapshot()))
}

// TestReplayListsInMapOrder checks the lists that recorded workspaces sort and others answer in
// map order. Ten items each make it near certain that map order would differ between the
// recording and a replay.
func TestReplayListsInMapOrder(t *testing.T) {
	s := newReplayServer(t)
	c := newReplayClient(t, s)
	for i := range 10 {
		c.call("POST", "/api/2.0/secrets/scopes/create", fmt.Sprintf(`{"scope": "scope-%d"}`, i))
		c.call("POST", "/api/2.0/sql/warehouses", fmt.Sprintf(`{"name": "warehouse-%d", "cluster_size": "2X-Small"}`, i))
	}
	c.call("GET", "/api/2.0/secrets/scopes/list", "")
	// Data sources are a JSON array, which call doesn't decode.
	c.send("GET", s.URL+"/api/2.0/preview/sql/data_sources", http.Header{"Authorization": {"Bearer " + replayToken}}, "")

	rec := c.workspace().Recording()
	require.NoError(t, VerifyReplay(t.Context(), newReplayServer(t), rec, c.workspace().Snapshot()))
}
