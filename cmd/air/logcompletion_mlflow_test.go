package aircmd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/databricks/databricks-sdk-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func mlflowCompletionSummary(outcome string) string {
	return "================================\nExecution Summary\n================================\nEnvironment setup: 0.1s\nUser code: 0.2s\nTime in container: 0.3s\n" + outcome + "\n================================\n"
}

type mlflowCompletionFixture struct {
	polls         atomic.Int32
	terminalSeen  atomic.Bool
	chunks        int
	terminalAfter int32
	content       func(poll int32, chunk int) (string, int)
	otherNode     string
}

func (f *mlflowCompletionFixture) server(t *testing.T) *httptest.Server {
	t.Helper()
	nodes := 1
	if f.otherNode != "" {
		nodes = 2
	}
	var base string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/2.2/jobs/runs/get":
			state := `{"life_cycle_state":"RUNNING"}`
			if f.terminalAfter > 0 && f.polls.Load() >= f.terminalAfter {
				f.terminalSeen.Store(true)
				state = `{"life_cycle_state":"TERMINATED","result_state":"FAILED"}`
			}
			_, _ = fmt.Fprintf(w, `{"run_id":5,"state":%s,"tasks":[{"run_id":101,"attempt_number":0,"ai_runtime_task":{"deployments":[{"compute":{"accelerator_type":"GPU_1xA10","accelerator_count":%d}}]}}]}`, state, nodes)
		case "/api/2.2/jobs/runs/get-output":
			_, _ = w.Write([]byte(`{"ai_runtime_task_output":{"mlflow_experiment_id":"exp","mlflow_run_id":"completion-run"}}`))
		case "/api/2.0/mlflow/runs/get":
			_, _ = w.Write([]byte(`{}`))
		case "/api/2.0/mlflow/artifacts/list":
			if r.URL.Query().Get("path") == "logs" {
				_, _ = w.Write([]byte(`{"files":[{"path":"logs/attempt_0","is_dir":true}]}`))
				return
			}
			f.polls.Add(1)
			logDir := r.URL.Query().Get("path")
			files := make([]map[string]string, f.chunks)
			for i := range files {
				files[i] = map[string]string{"path": fmt.Sprintf("%s/logs-%d.chunk.txt", logDir, i)}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"files": files})
		case "/api/2.0/mlflow/artifacts/credentials-for-read":
			signedURI := base + "/artifact?path=" + url.QueryEscape(r.URL.Query().Get("path"))
			_, _ = fmt.Fprintf(w, `{"credential_infos":[{"signed_uri":%q}]}`, signedURI)
		case "/artifact":
			var node, chunk int
			_, err := fmt.Sscanf(r.URL.Query().Get("path"), "logs/attempt_0/node_%d/logs-%d.chunk.txt", &node, &chunk)
			if !assert.NoError(t, err) {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			body, status := f.content(f.polls.Load(), chunk)
			if node == 1 {
				body, status = f.otherNode, http.StatusOK
			}
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	base = srv.URL
	t.Cleanup(srv.Close)
	return srv
}

func streamMLflowCompletion(t *testing.T, fixture *mlflowCompletionFixture, enabled bool) (bool, string) {
	t.Helper()
	oldInterval, oldSettleTime := retryCheckInterval, logCompletionSettleTime
	retryCheckInterval, logCompletionSettleTime = time.Millisecond, 0
	t.Cleanup(func() { retryCheckInterval, logCompletionSettleTime = oldInterval, oldSettleTime })
	srv := fixture.server(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var out bytes.Buffer
	req := logRequest{runID: 5, attempt: -1, tailLines: -1}
	nodes := 1
	if fixture.otherNode != "" {
		nodes = 2
	}
	if enabled {
		req.completion = &runLogCompletion{nodes: nodes}
	}
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: srv.URL, Token: "token", RateLimitPerSecond: 10000})
	require.NoError(t, err)
	success, err := streamMLflowLogs(ctx, w, &out,
		req, logRunStatus{lifeCycleState: "RUNNING", nodeCount: nodes})
	require.NoError(t, err)
	return success, out.String()
}

func TestMLflowLogsCompleteWhileJobsRunning(t *testing.T) {
	summary := mlflowCompletionSummary("Completed at Thu Nov 19 06:43:15 UTC 2026")
	fixture := &mlflowCompletionFixture{chunks: 1, content: func(int32, int) (string, int) { return summary, http.StatusOK }}
	success, out := streamMLflowCompletion(t, fixture, true)
	assert.True(t, success)
	assert.Equal(t, summary, out)
}

func TestMLflowCompletionSpansChunksAndWaitsForCompleteLine(t *testing.T) {
	summary := mlflowCompletionSummary("Completed at Thu Nov 19 06:43:15 UTC 2026")
	cut := strings.Index(summary, "Time in container:")
	fixture := &mlflowCompletionFixture{chunks: 2, content: func(poll int32, chunk int) (string, int) {
		if chunk == 0 {
			return summary[:cut], http.StatusOK
		}
		if poll < 4 {
			return strings.TrimSuffix(summary[cut:], "\n"), http.StatusOK
		}
		return summary[cut:], http.StatusOK
	}}
	success, out := streamMLflowCompletion(t, fixture, true)
	assert.True(t, success)
	assert.Equal(t, summary, out)
}

func TestMLflowCompletionDoesNotCountFailedReadsAsQuietPolls(t *testing.T) {
	summary := mlflowCompletionSummary("Completed at Thu Nov 19 06:43:15 UTC 2026")
	fixture := &mlflowCompletionFixture{chunks: 1, content: func(poll int32, _ int) (string, int) {
		if poll == 2 || poll == 3 {
			return "unavailable", http.StatusBadRequest
		}
		return summary, http.StatusOK
	}}
	success, out := streamMLflowCompletion(t, fixture, true)
	assert.True(t, success)
	assert.Equal(t, summary, out)
}

func TestMLflowCompletionWaitsForOutputAfterSummary(t *testing.T) {
	summary := mlflowCompletionSummary("Completed at Thu Nov 19 06:43:15 UTC 2026")
	fixture := &mlflowCompletionFixture{chunks: 1, terminalAfter: 8, content: func(poll int32, _ int) (string, int) {
		if poll == 1 {
			return summary, http.StatusOK
		}
		if poll < 6 {
			return summary + "pending", http.StatusOK
		}
		return summary + "pending\n", http.StatusOK
	}}
	success, out := streamMLflowCompletion(t, fixture, true)
	assert.False(t, success)
	assert.Equal(t, summary+"pending\n", out)
}

func TestMLflowCompletionRequiresOptIn(t *testing.T) {
	summary := mlflowCompletionSummary("Completed at Thu Nov 19 06:43:15 UTC 2026")
	fixture := &mlflowCompletionFixture{chunks: 1, terminalAfter: 5, content: func(int32, int) (string, int) { return summary, http.StatusOK }}
	success, out := streamMLflowCompletion(t, fixture, false)
	assert.False(t, success)
	assert.Equal(t, summary, out)
}

func TestMLflowCompletionFinalizesRotatedPartialChunk(t *testing.T) {
	summary := mlflowCompletionSummary("Completed at Thu Nov 19 06:43:15 UTC 2026")
	fixture := &mlflowCompletionFixture{chunks: 2, content: func(_ int32, chunk int) (string, int) {
		if chunk == 0 {
			return "earlier partial", http.StatusOK
		}
		return " line\n" + summary, http.StatusOK
	}}
	success, out := streamMLflowCompletion(t, fixture, true)
	assert.True(t, success)
	assert.Equal(t, "earlier partial\n line\n"+summary, out)
}

func TestMLflowCompletionKeepsJobsFailure(t *testing.T) {
	for _, outcome := range []string{"Completed at Thu Nov 19 06:43:15 UTC 2026", "ERROR: Script failed with exit code 7 after 1s"} {
		t.Run(outcome, func(t *testing.T) {
			summary := mlflowCompletionSummary(outcome)
			fixture := &mlflowCompletionFixture{chunks: 1, terminalAfter: 1, content: func(int32, int) (string, int) { return summary, http.StatusOK }}
			success, out := streamMLflowCompletion(t, fixture, true)
			assert.False(t, success)
			assert.Equal(t, summary, out)
			assert.True(t, fixture.terminalSeen.Load())
		})
	}
}

func TestMLflowCompletionChecksOtherNode(t *testing.T) {
	summary := mlflowCompletionSummary("Completed at Thu Nov 19 06:43:15 UTC 2026")
	fixture := &mlflowCompletionFixture{chunks: 1, terminalAfter: 12, content: func(int32, int) (string, int) { return summary, http.StatusOK }, otherNode: mlflowCompletionSummary("ERROR: Script failed with exit code 7 after 1s")}
	success, out := streamMLflowCompletion(t, fixture, true)
	assert.False(t, success)
	assert.Equal(t, summary, out)
}
