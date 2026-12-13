package testserver

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const embeddedTestHost = "https://my-workspace.test"

func newTestEmbedded(t *testing.T) *Embedded {
	e, err := NewEmbedded(t.Context(), EmbeddedOptions{Host: embeddedTestHost, Logf: t.Logf})
	require.NoError(t, err)
	t.Cleanup(e.Close)
	return e
}

// call sends a request through the embedded server and returns the status and body.
func call(t *testing.T, e *Embedded, method, url, token, body string) (int, string) {
	req, err := http.NewRequestWithContext(t.Context(), method, url, strings.NewReader(body))
	require.NoError(t, err)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := (&http.Client{Transport: e}).Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, string(data)
}

func TestEmbeddedCreateAndGetJob(t *testing.T) {
	e := newTestEmbedded(t)

	status, body := call(t, e, "POST", embeddedTestHost+"/api/2.2/jobs/create", "any-token", `{"name": "my job"}`)
	require.Equal(t, http.StatusOK, status, body)
	var created jobs.CreateResponse
	require.NoError(t, json.Unmarshal([]byte(body), &created))
	require.NotZero(t, created.JobId)

	// A different token sees the same workspace.
	status, body = call(t, e, "GET", embeddedTestHost+"/api/2.2/jobs/get?job_id="+jsonNumber(created.JobId), "other-token", "")
	require.Equal(t, http.StatusOK, status, body)
	var job jobs.Job
	require.NoError(t, json.Unmarshal([]byte(body), &job))
	assert.Equal(t, "my job", job.Settings.Name)
	assert.Equal(t, TestUser.UserName, job.CreatorUserName)

	assert.Contains(t, e.Workspace().Jobs, created.JobId)
}

func TestEmbeddedUnknownRoute(t *testing.T) {
	e := newTestEmbedded(t)
	status, body := call(t, e, "GET", embeddedTestHost+"/api/2.0/no/such/thing", "", "")
	assert.Equal(t, http.StatusNotImplemented, status)
	assert.Contains(t, body, "the built-in fake workspace does not model GET /api/2.0/no/such/thing")
}

func TestEmbeddedTestOnlyEndpointsAbsent(t *testing.T) {
	e := newTestEmbedded(t)
	for _, path := range []string{
		"/__testserver/kill",
		"/__testserver/fault",
		"/__testserver/hook",
		"/__testserver/files/endpoints",
		"/__testserver/files/expire-urls",
		"/__testserver/genie/agents/abc/move",
		"/__testserver/git-webhooks/webhook-triggers/abc/attempts",
		"/driver-proxy-api/o/1/cluster/22/ssh",
		"/api/2.0/fs/create-upload-part-urls",
		"/api/2.0/fs/create-download-url",
	} {
		status, body := call(t, e, "POST", embeddedTestHost+path, "", `{"pattern": "GET /api/2.0/preview/scim/v2/Me"}`)
		assert.Equal(t, http.StatusNotImplemented, status, path)
		assert.Contains(t, body, "does not model POST "+path)
	}

	// No rule was set: /Me still answers.
	status, _ := call(t, e, "GET", embeddedTestHost+"/api/2.0/preview/scim/v2/Me", "", "")
	assert.Equal(t, http.StatusOK, status)
}

func TestEmbeddedInjectErrorIsContent(t *testing.T) {
	e := newTestEmbedded(t)
	status, body := call(t, e, "POST", embeddedTestHost+"/api/2.2/jobs/create", "", `{"name": "INJECT_ERROR"}`)
	require.Equal(t, http.StatusOK, status, body)
	var created jobs.CreateResponse
	require.NoError(t, json.Unmarshal([]byte(body), &created))
	assert.Equal(t, "INJECT_ERROR", e.Workspace().Jobs[created.JobId].Settings.Name)
}

func TestEmbeddedTokenSelectsNoMode(t *testing.T) {
	e := newTestEmbedded(t)
	for _, token := range []string{"", ServicePrincipalTokenPrefix + "x", GuestServicePrincipalTokenPrefix + "x", EventualConsistencyTokenPrefix + "x"} {
		status, body := call(t, e, "GET", embeddedTestHost+"/api/2.0/preview/scim/v2/Me", token, "")
		require.Equal(t, http.StatusOK, status, body)
		var me iam.User
		require.NoError(t, json.Unmarshal([]byte(body), &me))
		assert.Equal(t, TestUser.UserName, me.UserName, token)
	}
}

func TestEmbeddedRefusesOtherHosts(t *testing.T) {
	e := newTestEmbedded(t)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://elsewhere.test/api/2.0/preview/scim/v2/Me", nil)
	require.NoError(t, err)
	resp, err := e.RoundTrip(req)
	if resp != nil {
		resp.Body.Close()
	}
	assert.ErrorContains(t, err, "does not answer requests to elsewhere.test")
}

func TestEmbeddedHostIsCaseInsensitive(t *testing.T) {
	e := newTestEmbedded(t)
	status, _ := call(t, e, "GET", "https://MY-WORKSPACE.test/api/2.0/preview/scim/v2/Me", "", "")
	assert.Equal(t, http.StatusOK, status)
}

func TestEmbeddedRunDoesNotExecuteTasks(t *testing.T) {
	e := newTestEmbedded(t)

	// A task whose code is in the workspace: the regular server would run it with uv.
	status, body := call(t, e, "POST", embeddedTestHost+"/api/2.0/workspace/import", "",
		`{"path": "/Workspace/Users/tester@databricks.com/main.py", "format": "AUTO", "content": "cHJpbnQoMSk="}`)
	require.Equal(t, http.StatusOK, status, body)

	status, body = call(t, e, "POST", embeddedTestHost+"/api/2.2/jobs/create", "",
		`{"name": "j", "tasks": [{"task_key": "t", "spark_python_task": {"python_file": "/Workspace/Users/tester@databricks.com/main.py"}}]}`)
	require.Equal(t, http.StatusOK, status, body)
	var created jobs.CreateResponse
	require.NoError(t, json.Unmarshal([]byte(body), &created))

	status, body = call(t, e, "POST", embeddedTestHost+"/api/2.2/jobs/run-now", "", `{"job_id": `+jsonNumber(created.JobId)+`}`)
	require.Equal(t, http.StatusOK, status, body)
	var run jobs.RunNowResponse
	require.NoError(t, json.Unmarshal([]byte(body), &run))

	r := e.Workspace().JobRuns[run.RunId]
	require.Len(t, r.Tasks, 1)
	assert.Equal(t, jobs.RunResultStateSuccess, r.Tasks[0].State.ResultState)
	assert.NotContains(t, e.Workspace().JobRunOutputs, r.Tasks[0].RunId)
}

func TestEmbeddedPanicFailsRequest(t *testing.T) {
	e := newTestEmbedded(t)
	e.server.Handle("GET", "/api/2.0/panics", func(Request) any { panic("boom") })
	status, body := call(t, e, "GET", embeddedTestHost+"/api/2.0/panics", "", "")
	assert.Equal(t, http.StatusInternalServerError, status)
	assert.Contains(t, body, "boom")
}

func TestEmbeddedRoundTripKeepsRequest(t *testing.T) {
	e := newTestEmbedded(t)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, embeddedTestHost+"/api/2.0/workspace/get-status?path=%2FUsers", nil)
	require.NoError(t, err)
	req.URL.RawPath = "/api/2.0/workspace/get-status"
	resp, err := e.RoundTrip(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "/api/2.0/workspace/get-status", req.URL.RawPath)
	assert.Same(t, req, resp.Request)
}

func TestEmbeddedFilesEndpointsOfferNoPresignedURLs(t *testing.T) {
	e := newTestEmbedded(t)
	status, body := call(t, e, http.MethodGet, embeddedTestHost+"/api/2.0/fs/endpoints", "", "")
	require.Equal(t, http.StatusOK, status, body)
	assert.JSONEq(t, `{"endpoints": [{"api": "FILES_API", "api_version": "2.0", "multipart_upload_supported": false, "scheme": "https", "hostname": "my-workspace.test"}]}`, body)
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("disk on fire") }

func TestEmbeddedBodyReadErrorFailsRequest(t *testing.T) {
	e := newTestEmbedded(t)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, embeddedTestHost+"/api/2.2/jobs/create", failingReader{})
	require.NoError(t, err)
	resp, err := e.RoundTrip(req)
	if resp != nil {
		resp.Body.Close()
	}
	assert.ErrorContains(t, err, "disk on fire")
	assert.Empty(t, e.Workspace().Jobs)
}

func TestEmbeddedStopWaitsForRequestsInFlight(t *testing.T) {
	e := newTestEmbedded(t)
	entered := make(chan struct{})
	release := make(chan struct{})
	e.server.Handle("GET", "/api/2.0/slow", func(Request) any {
		close(entered)
		<-release
		return map[string]string{}
	})

	slow, err := http.NewRequestWithContext(t.Context(), http.MethodGet, embeddedTestHost+"/api/2.0/slow", nil)
	require.NoError(t, err)
	done := make(chan int)
	go func() {
		resp, err := e.RoundTrip(slow)
		if err != nil {
			done <- 0
			return
		}
		resp.Body.Close()
		done <- resp.StatusCode
	}()
	<-entered

	stopped := make(chan struct{})
	go func() {
		e.Stop()
		close(stopped)
	}()
	select {
	case <-stopped:
		t.Fatal("Stop returned while a request was being handled")
	case <-time.After(50 * time.Millisecond):
	}

	close(release)
	assert.Equal(t, http.StatusOK, <-done)
	<-stopped

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, embeddedTestHost+"/api/2.0/preview/scim/v2/Me", nil)
	require.NoError(t, err)
	resp, err := e.RoundTrip(req)
	if resp != nil {
		resp.Body.Close()
	}
	assert.ErrorContains(t, err, "the built-in fake workspace is closed")
}

func TestEmbeddedReportsTheWorkspaceID(t *testing.T) {
	for _, tc := range []struct {
		configured, want string
	}{
		{"1234567890123456", "1234567890123456"},
		{"", "900800700600"},
		{"none", "900800700600"},
		{"0d2a2b6e-1b0c-4a5e-9a0e-3c1f2f4e5d6c", "900800700600"},
	} {
		t.Run(tc.configured, func(t *testing.T) {
			e, err := NewEmbedded(t.Context(), EmbeddedOptions{Host: embeddedTestHost, WorkspaceID: tc.configured, Logf: t.Logf})
			require.NoError(t, err)
			t.Cleanup(e.Close)

			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, embeddedTestHost+"/api/2.0/preview/scim/v2/Me", nil)
			require.NoError(t, err)
			resp, err := e.RoundTrip(req)
			require.NoError(t, err)
			resp.Body.Close()
			assert.Equal(t, tc.want, resp.Header.Get("X-Databricks-Org-Id"))

			_, body := call(t, e, http.MethodGet, embeddedTestHost+"/api/2.1/unity-catalog/current-metastore-assignment", "", "")
			assert.Contains(t, body, `"workspace_id": `+tc.want)

			_, body = call(t, e, http.MethodGet, embeddedTestHost+"/.well-known/databricks-config", "", "")
			assert.Contains(t, body, `"workspace_id": "`+tc.want+`"`)
		})
	}
}

func jsonNumber(n int64) string {
	data, _ := json.Marshal(n)
	return string(data)
}
