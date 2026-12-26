package aircmd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/exitcode"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/databricks-sdk-go/experimental/mocks"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLogsCommandShape(t *testing.T) {
	cmd := newLogsCommand()
	assert.Equal(t, "logs JOB_RUN_ID", cmd.Use)
	assert.Empty(t, cmd.Commands(), "logs must not register subcommands")
	assert.NoError(t, cmd.Args(cmd, []string{"123"}))
	assert.Error(t, cmd.Args(cmd, []string{}))
	assert.Error(t, cmd.Args(cmd, []string{"1", "2"}))

	// --review is hidden.
	review := cmd.Flags().Lookup("review")
	require.NotNil(t, review)
	assert.True(t, review.Hidden)
	assert.NotNil(t, cmd.Flags().Lookup("tail"))
	assert.Nil(t, cmd.Flags().Lookup("lines"))
}

// runLogsCmd invokes the logs command's RunE with the given flags against a mock
// (no-HTTP) workspace client. Used for input validation that fails before any
// API call.
func runLogsCmd(t *testing.T, args []string, flagsToSet map[string]string) error {
	t.Helper()
	m := mocks.NewMockWorkspaceClient(t)
	ctx := cmdctx.SetWorkspaceClient(cmdio.MockDiscard(t.Context()), m.WorkspaceClient)
	cmd := withOutput(newLogsCommand(), flags.OutputText)
	for k, v := range flagsToSet {
		require.NoError(t, cmd.Flags().Set(k, v))
	}
	cmd.SetContext(ctx)
	return cmd.RunE(cmd, args)
}

func TestLogsFlagValidation(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		flags   map[string]string
		wantMsg string
	}{
		{
			name:    "tail and minutes are mutually exclusive",
			args:    []string{"5"},
			flags:   map[string]string{"tail": "100", "minutes": "10"},
			wantMsg: "cannot combine --tail with --minutes",
		},
		{
			name:    "negative tail rejected",
			args:    []string{"5"},
			flags:   map[string]string{"tail": "-1"},
			wantMsg: "invalid --tail",
		},
		{
			name:    "zero tail rejected",
			args:    []string{"5"},
			flags:   map[string]string{"tail": "0"},
			wantMsg: "invalid --tail",
		},
		{
			name:    "negative minutes rejected",
			args:    []string{"5"},
			flags:   map[string]string{"minutes": "-1"},
			wantMsg: "invalid --minutes",
		},
		{
			name:    "review not implemented",
			args:    []string{"5"},
			flags:   map[string]string{"review": "true"},
			wantMsg: "--review is not implemented yet",
		},
		{
			name:    "invalid run id",
			args:    []string{"abc"},
			wantMsg: "invalid JOB_RUN_ID",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := runLogsCmd(t, tt.args, tt.flags)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.wantMsg)
			assert.Equal(t, exitcode.Usage, root.ExitStatus(err))
		})
	}
}

func invalidNodeLogsServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/2.2/jobs/runs/get":
			_, _ = w.Write([]byte(`{
				"run_id": 5,
				"state": {"life_cycle_state": "TERMINATED", "result_state": "SUCCESS"},
				"tasks": [{
					"run_id": 456,
					"ai_runtime_task": {"deployments": [{"compute": {"accelerator_type": "GPU_1xA10", "accelerator_count": 1}}]}
				}]
			}`))
		case strings.Contains(r.URL.Path, "/logs"):
			t.Errorf("logs endpoint called for an invalid node index")
		default:
			_, _ = w.Write([]byte(`{"userName":"u@example.com"}`))
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestLogsRejectsOutOfRangeNode(t *testing.T) {
	srv := invalidNodeLogsServer(t)
	ctx := cmdctx.SetWorkspaceClient(cmdio.MockDiscard(t.Context()), newTestWorkspaceClient(t, srv.URL))
	cmd := withOutput(&cobra.Command{}, flags.OutputText)
	cmd.SetContext(ctx)

	err := runLogs(ctx, cmd, logRequest{runID: 5, node: 1, nodeSet: true, attempt: -1, tailLines: -1})
	require.Error(t, err)
	assert.Equal(t, "invalid --node 1: run has 1 node(s), indexed 0 to 0", err.Error())
}

func TestLogsRejectsOutOfRangeNodeJSON(t *testing.T) {
	srv := invalidNodeLogsServer(t)
	var buf bytes.Buffer
	ctx := cmdio.InContext(t.Context(), cmdio.NewIO(t.Context(), flags.OutputJSON, nil, &buf, &buf, "", ""))
	ctx = cmdctx.SetWorkspaceClient(ctx, newTestWorkspaceClient(t, srv.URL))
	cmd := withOutput(&cobra.Command{}, flags.OutputJSON)
	cmd.SetContext(ctx)

	err := runLogs(ctx, cmd, logRequest{runID: 5, node: 1, nodeSet: true, attempt: -1, tailLines: -1, jsonOutput: true})
	require.ErrorIs(t, err, root.ErrAlreadyPrinted)

	var got errorEnvelope
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	assert.Equal(t, jsonError{
		Code:    "INVALID_ARGS",
		Kind:    "PERMANENT",
		Message: "invalid --node 1: run has 1 node(s), indexed 0 to 0",
	}, got.Error)
}

func TestLogsSkipsNodeValidationWhenNodeCountCannotBeResolved(t *testing.T) {
	tests := []struct {
		name string
		task string
	}{
		{
			name: "legacy GenAI accelerator type",
			task: `"gen_ai_compute_task": {"compute": {"gpu_type": "h100_80gb", "num_gpus": 8}}`,
		},
		{
			name: "unknown accelerator type",
			task: `"ai_runtime_task": {"deployments": [{"compute": {"accelerator_type": "GPU_8xFuture", "accelerator_count": 8}}]}`,
		},
		{
			name: "zero accelerator count",
			task: `"ai_runtime_task": {"deployments": [{"compute": {"accelerator_type": "GPU_1xA10", "accelerator_count": 0}}]}`,
		},
		{
			name: "partial node accelerator count",
			task: `"ai_runtime_task": {"deployments": [{"compute": {"accelerator_type": "GPU_8xH100", "accelerator_count": 4}}]}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.URL.Path == "/api/2.2/jobs/runs/get":
					_, _ = fmt.Fprintf(w, `{
						"run_id": 5,
						"start_time": 1000,
						"end_time": 2000,
						"state": {"life_cycle_state": "TERMINATED", "result_state": "SUCCESS"},
						"tasks": [{"run_id": 456, %s}]
					}`, tt.task)
				case strings.HasPrefix(r.URL.Path, "/api/2.0/ai-training/workflows/by-run-id/"):
					_, _ = w.Write([]byte(`{"log_records": [{"time_unix_nano": 1000000000, "body": "node log", "node_index": 0}]}`))
				default:
					_, _ = w.Write([]byte(`{"userName":"u@example.com"}`))
				}
			}))
			t.Cleanup(srv.Close)

			var out bytes.Buffer
			ctx := cmdctx.SetWorkspaceClient(cmdio.MockDiscard(t.Context()), newTestWorkspaceClient(t, srv.URL))
			cmd := withOutput(&cobra.Command{}, flags.OutputText)
			cmd.SetContext(ctx)
			cmd.SetOut(&out)

			err := runLogs(ctx, cmd, logRequest{runID: 5, node: 0, nodeSet: true, attempt: -1, tailLines: -1})
			require.NoError(t, err)
			assert.Equal(t, "node log\n", out.String())
		})
	}
}

// completedRunLogsServer serves a terminal runs/get and a single page of
// Bricklens logs (newest-first, as the tail fetch requests). A successful fetch
// never needs the Me() credential probe, so the server fails the test on one.
func completedRunLogsServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/2.2/jobs/runs/get":
			_, _ = w.Write([]byte(`{
				"run_id": 5,
				"start_time": 1000,
				"end_time": 2000,
				"state": {"life_cycle_state": "TERMINATED", "result_state": "SUCCESS"},
				"tasks": [{"attempt_number": 0}]
			}`))
		case strings.HasPrefix(r.URL.Path, "/api/2.0/ai-training/workflows/by-run-id/"):
			// Newest-first, as drainTail requests; reversed to oldest-first on print.
			_, _ = w.Write([]byte(`{"log_records": [
				{"time_unix_nano": 2000000000, "body": "line two", "node_index": 0},
				{"time_unix_nano": 1000000000, "body": "line one", "node_index": 0}
			]}`))
		case strings.HasSuffix(r.URL.Path, "/scim/v2/Me"):
			t.Errorf("unexpected Me() probe on a successful logs fetch")
			w.WriteHeader(http.StatusInternalServerError)
		default:
			// SDK config discovery.
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestLogsCompletedRunTail(t *testing.T) {
	srv := completedRunLogsServer(t)
	var buf bytes.Buffer
	ctx := cmdctx.SetWorkspaceClient(cmdio.MockDiscard(t.Context()), newTestWorkspaceClient(t, srv.URL))
	cmd := withOutput(&cobra.Command{}, flags.OutputText)
	cmd.SetContext(ctx)
	cmd.SetOut(&buf)

	// Drive runLogs directly (bypassing PreRunE auth wiring) with a resolved request.
	err := runLogs(ctx, cmd, logRequest{runID: 5, node: 0, attempt: -1, tailLines: -1})
	require.NoError(t, err)

	// Records print oldest-first regardless of the newest-first fetch order.
	assert.Equal(t, "line one\nline two\n", buf.String())
}

// mlflowFallbackServer serves a terminal run whose Bricklens endpoint is gated
// off (FEATURE_DISABLED), plus the full MLflow artifact path the fallback walks:
// runs/get-output (MLflow ids), artifacts/list (logs dir + chunk file),
// credentials-for-read (pre-signed URL), and the pre-signed chunk bytes itself.
func mlflowFallbackServer(t *testing.T) *httptest.Server {
	t.Helper()
	var base string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/2.2/jobs/runs/get":
			_, _ = w.Write([]byte(`{
				"run_id": 5,
				"state": {"life_cycle_state": "TERMINATED", "result_state": "SUCCESS"},
				"tasks": [{"run_id": 456, "attempt_number": 0}]
			}`))
		case strings.HasPrefix(r.URL.Path, "/api/2.0/ai-training/workflows/by-run-id/"):
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error_code": "FEATURE_DISABLED", "message": "bricklens logs gated off"}`))
		case r.URL.Path == "/api/2.2/jobs/runs/get-output":
			_, _ = w.Write([]byte(`{"ai_runtime_task_output": {"mlflow_experiment_id": "exp1", "mlflow_run_id": "run1"}}`))
		case r.URL.Path == "/api/2.0/mlflow/artifacts/list":
			// The logs dir probe (format discovery) and the per-node chunk listing
			// both hit this; return the old-format node dir and one chunk file.
			if r.URL.Query().Get("path") == "logs" {
				_, _ = w.Write([]byte(`{"files": [{"path": "logs/node_0", "is_dir": true}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"files": [{"path": "logs/node_0/logs-0.chunk.txt", "file_size": 12}]}`))
		case r.URL.Path == "/api/2.0/mlflow/artifacts/credentials-for-read":
			_, _ = w.Write([]byte(`{"credential_infos": [{"signed_uri": "` + base + `/presigned"}]}`))
		case r.URL.Path == "/presigned":
			_, _ = w.Write([]byte("line one\nline two\n"))
		default:
			_, _ = w.Write([]byte(`{"userName":"u@example.com"}`))
		}
	}))
	base = srv.URL
	t.Cleanup(srv.Close)
	return srv
}

func TestLogsFallsBackToMLflow(t *testing.T) {
	srv := mlflowFallbackServer(t)
	var buf bytes.Buffer
	ctx := cmdctx.SetWorkspaceClient(cmdio.MockDiscard(t.Context()), newTestWorkspaceClient(t, srv.URL))
	cmd := withOutput(&cobra.Command{}, flags.OutputText)
	cmd.SetContext(ctx)
	cmd.SetOut(&buf)

	// Bricklens is gated off, so fetchLogs routes to the MLflow fallback, which
	// resolves the MLflow run, lists the chunk, downloads it via the pre-signed
	// URL, and prints its lines.
	err := runLogs(ctx, cmd, logRequest{runID: 5, node: 0, attempt: -1, tailLines: -1})
	require.NoError(t, err)
	assert.Equal(t, "line one\nline two\n", buf.String())
}

func TestFetchLogsRetryNotificationDeduplicatedAcrossFallback(t *testing.T) {
	oldRetryInterval := retryCheckInterval
	retryCheckInterval = time.Millisecond
	t.Cleanup(func() { retryCheckInterval = oldRetryInterval })

	var base string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/2.2/jobs/runs/get":
			_, _ = w.Write([]byte(`{"run_id":5,"state":{"life_cycle_state":"TERMINATED","result_state":"SUCCESS"},"tasks":[{"run_id":101,"attempt_number":1}]}`))
		case strings.HasPrefix(r.URL.Path, "/api/2.0/ai-training/workflows/by-run-id/"):
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error_code":"FEATURE_DISABLED","message":"gated off"}`))
		case r.URL.Path == "/api/2.2/jobs/runs/get-output":
			_, _ = w.Write([]byte(`{"ai_runtime_task_output":{"mlflow_experiment_id":"exp","mlflow_run_id":"run"}}`))
		case r.URL.Path == "/api/2.0/mlflow/artifacts/list":
			if r.URL.Query().Get("path") == "logs" {
				_, _ = w.Write([]byte(`{"files":[{"path":"logs/attempt_1","is_dir":true}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"files":[{"path":"logs/attempt_1/node_0/logs-0.chunk.txt"}]}`))
		case r.URL.Path == "/api/2.0/mlflow/artifacts/credentials-for-read":
			_, _ = w.Write([]byte(`{"credential_infos":[{"signed_uri":"` + base + `/artifact"}]}`))
		case r.URL.Path == "/artifact":
			_, _ = w.Write([]byte("retry log\n"))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	base = srv.URL
	t.Cleanup(srv.Close)

	initial := logRunStatus{
		lifeCycleState:           "RUNNING",
		latestAttempt:            1,
		latestTaskLifeCycleState: "WAITING_FOR_RETRY",
	}
	maxRetries := 3
	var out bytes.Buffer
	success, err := fetchLogs(t.Context(), newTestWorkspaceClient(t, srv.URL), &out, logRequest{
		runID:        5,
		attempt:      -1,
		tailLines:    -1,
		jsonOutput:   true,
		maxRetries:   &maxRetries,
		retryTracker: newRetryTracker(logRunStatus{}),
	}, initial)
	require.NoError(t, err)
	assert.True(t, success)
	assert.Equal(t, 1, strings.Count(out.String(), `"type":"RETRY"`))
	assert.Contains(t, out.String(), `"retry":1`)
	assert.Contains(t, out.String(), `"max_retries":3`)
	assert.Contains(t, out.String(), `"line":"retry log"`)
}

func TestLogsCommandPrintsGuidanceWhenStreamingIsInterrupted(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/2.2/jobs/runs/get":
			_, _ = w.Write([]byte(`{"run_id":5,"state":{"life_cycle_state":"RUNNING"},"tasks":[{"run_id":456}]}`))
		case strings.HasSuffix(r.URL.Path, "/logs"):
			cancel()
			_, _ = w.Write([]byte(`{"log_records":[]}`))
		default:
			_, _ = w.Write([]byte(`{"userName":"u@example.com"}`))
		}
	}))
	t.Cleanup(srv.Close)

	var buf bytes.Buffer
	client := newTestWorkspaceClient(t, srv.URL)
	client.Config.Profile = "team profile"
	client.Config.WorkspaceID = "42"
	ctx = cmdio.InContext(ctx, cmdio.NewIO(ctx, flags.OutputText, nil, &buf, &buf, "", ""))
	ctx = cmdctx.SetWorkspaceClient(ctx, client)
	cmd := withOutput(newLogsCommand(), flags.OutputText)
	cmd.SetContext(ctx)
	cmd.SetOut(&buf)
	require.NoError(t, cmd.Flags().Set("follow", "true"))

	err := cmd.RunE(cmd, []string{"5"})
	require.ErrorIs(t, err, root.ErrAlreadyPrinted)
	assert.Contains(t, buf.String(), "View job run at: "+srv.URL+"/jobs/runs/5?o=42\n\nStreaming logs interrupted.")
	assert.Contains(t, buf.String(), "To check status:\ndatabricks air get 5 -p 'team profile'")
	assert.Contains(t, buf.String(), "To resume streaming logs:\ndatabricks air logs 5 --follow -p 'team profile'")
}

// activeRunPastRetryServer serves a still-RUNNING run with two attempts and a
// single page of Bricklens logs. runs/get always returns RUNNING; a test that
// follows the run would poll forever, so it also asserts the static path never
// loops.
func activeRunPastRetryServer(t *testing.T, getRunHits *int) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/2.2/jobs/runs/get":
			*getRunHits++
			_, _ = w.Write([]byte(`{
				"run_id": 9,
				"start_time": 1700000000000,
				"state": {"life_cycle_state": "RUNNING"},
				"tasks": [{"attempt_number": 0}, {"attempt_number": 1}]
			}`))
		case strings.HasPrefix(r.URL.Path, "/api/2.0/ai-training/workflows/by-run-id/"):
			_, _ = w.Write([]byte(`{"log_records": [
				{"time_unix_nano": 1700000001000000000, "body": "retry 0 log", "node_index": 0}
			]}`))
		default:
			_, _ = w.Write([]byte(`{"userName":"u@example.com"}`))
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestLogsPrintsActiveRunOnceByDefault(t *testing.T) {
	var runGets, logReads int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/2.2/jobs/runs/get":
			runGets++
			_, _ = w.Write([]byte(`{"run_id":1,"start_time":10000,"state":{"life_cycle_state":"RUNNING"},"tasks":[{"run_id":2,"attempt_number":0}]}`))
		case strings.HasSuffix(r.URL.Path, "/logs"):
			logReads++
			_, _ = w.Write([]byte(`{"log_records":[{"record_id":"a","time_unix_nano":20000000000,"body":"epoch 1"}]}`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	t.Cleanup(srv.Close)

	// Without --follow an active run prints what is there and exits 0, with no
	// run link (that only frames a stream).
	assert.Equal(t, "epoch 1\n", runLogsCommand(t, srv.URL, "1", "--tail", "50"))
	assert.Equal(t, 1, runGets, "no status polling after the initial resolve")
	assert.Equal(t, 1, logReads)
}

func TestLogsRejectsFollowWithDownload(t *testing.T) {
	var buf bytes.Buffer
	ctx := cmdio.InContext(t.Context(), cmdio.NewIO(t.Context(), flags.OutputText, nil, &buf, &buf, "", ""))
	cmd := withOutput(newLogsCommand(), flags.OutputText)
	cmd.SetContext(ctx)
	cmd.SetOut(&buf)
	cmd.SetErr(&buf)
	require.NoError(t, cmd.ParseFlags([]string{"--follow", "--download-to", t.TempDir()}))

	err := cmd.RunE(cmd, []string{"1"})
	require.Error(t, err)
	assert.Contains(t, err.Error()+buf.String(), "cannot be combined with --follow")
}

func TestLogsPastRetryOfActiveRunIsStatic(t *testing.T) {
	var getRunHits int
	srv := activeRunPastRetryServer(t, &getRunHits)
	var buf bytes.Buffer
	ctx := cmdctx.SetWorkspaceClient(cmdio.MockDiscard(t.Context()), newTestWorkspaceClient(t, srv.URL))
	cmd := withOutput(&cobra.Command{}, flags.OutputText)
	cmd.SetContext(ctx)
	cmd.SetOut(&buf)

	// --retry 0 on a RUNNING run whose latest attempt is 1: the past attempt's
	// logs render once instead of following the run (which would never terminate).
	// The run is still active, so there is no failure to report — printing the
	// logs succeeded, and the command exits 0.
	err := runLogs(ctx, cmd, logRequest{runID: 9, node: 0, attempt: 0, tailLines: -1})
	require.NoError(t, err)
	assert.Equal(t, "retry 0 log\n", buf.String())

	// Exactly one runs/get: the initial status resolve in runLogs. The static
	// streamer must not re-poll (that is the loop this test guards against).
	assert.Equal(t, 1, getRunHits)
}

func TestLogsCommandRepeatsRunLinkAfterStreaming(t *testing.T) {
	for _, result := range []string{"SUCCESS", "FAILED"} {
		for _, output := range []flags.Output{flags.OutputText, flags.OutputJSON} {
			t.Run(result+"/"+string(output), func(t *testing.T) {
				srv := watchServer(t, result)
				var buf bytes.Buffer
				ctx := cmdio.InContext(t.Context(), cmdio.NewIO(t.Context(), output, nil, &buf, &buf, "", ""))
				ctx = cmdctx.SetWorkspaceClient(ctx, newTestWorkspaceClient(t, srv.URL))
				cmd := withOutput(newLogsCommand(), output)
				cmd.SetContext(ctx)
				cmd.SetOut(&buf)
				require.NoError(t, cmd.Flags().Set("follow", "true"))

				err := cmd.RunE(cmd, []string{"777"})
				if result == "FAILED" {
					require.ErrorIs(t, err, root.ErrAlreadyPrinted)
				} else {
					require.NoError(t, err)
				}
				if output == flags.OutputJSON {
					assert.Contains(t, buf.String(), `"line":"step 2"`)
					assert.NotContains(t, buf.String(), "View job run at:")
				} else {
					// The first fetch already returns logs, so no waiting status prints.
					assert.Equal(t, "step 1\nstep 2\n\nView job run at: "+srv.URL+"/jobs/runs/777\n", buf.String())
				}
			})
		}
	}
}

func TestLogsNodeScope(t *testing.T) {
	tests := []struct {
		name             string
		acceleratorCount int
		args             []string
		terminal         bool
		pastRetry        bool
		want             string
	}{
		{
			name:             "multinode",
			acceleratorCount: 16,
			args:             []string{"--follow"},
			want:             "Streaming logs from node 0 of 2...\n",
		},
		{
			name:             "explicit node",
			acceleratorCount: 16,
			args:             []string{"--follow", "--node", "1"},
			want:             "Streaming logs from node 1 of 2...\n",
		},
		{
			name:             "single node",
			acceleratorCount: 8,
			args:             []string{"--follow"},
		},
		{
			name: "unresolved node count",
			args: []string{"--follow"},
		},
		{
			name:             "json",
			acceleratorCount: 16,
			args:             []string{"--follow", "--output", "json"},
		},
		{
			name:             "completed",
			acceleratorCount: 16,
			args:             []string{"--follow"},
			terminal:         true,
			want:             "Showing logs from node 0 of 2...\n",
		},
		{
			name:             "past retry",
			acceleratorCount: 16,
			args:             []string{"--follow", "--retry", "0"},
			pastRetry:        true,
			want:             "Showing logs from node 0 of 2...\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			oldPollInterval := bricklensPollInterval
			bricklensPollInterval = time.Millisecond
			t.Cleanup(func() { bricklensPollInterval = oldPollInterval })
			var runGets atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				switch {
				case request.URL.Path == "/api/2.2/jobs/runs/get":
					state := `"state":{"life_cycle_state":"RUNNING"}`
					if runGets.Add(1) > 1 || tt.terminal {
						state = `"end_time":1700000012000,"state":{"life_cycle_state":"TERMINATED","result_state":"SUCCESS"}`
					}
					laterAttempt := ""
					if tt.pastRetry {
						laterAttempt = `,{"run_id":3,"attempt_number":1}`
					}
					_, _ = fmt.Fprintf(writer, `{"run_id":1,"start_time":1700000000000,%s,"tasks":[{"run_id":2,"attempt_number":0,"ai_runtime_task":{"deployments":[{"compute":{"accelerator_type":"GPU_8xH100","accelerator_count":%d}}]}}%s]}`, state, tt.acceleratorCount, laterAttempt)
				case strings.HasSuffix(request.URL.Path, "/logs"):
					_, _ = writer.Write([]byte(`{"log_records":[{"time_unix_nano":1700000001000000000,"body":"training log"}]}`))
				default:
					_, _ = writer.Write([]byte(`{}`))
				}
			}))
			t.Cleanup(srv.Close)

			var stdout, stderr bytes.Buffer
			output := flags.OutputText
			if slices.Contains(tt.args, "json") {
				output = flags.OutputJSON
			}
			ctx := cmdio.InContext(t.Context(), cmdio.NewTestIOWith(nil, &stdout, &stderr, cmdio.TestOptions{}))
			ctx = cmdctx.SetWorkspaceClient(ctx, newTestWorkspaceClient(t, srv.URL))
			cmd := withOutput(newLogsCommand(), output)
			cmd.SetContext(ctx)
			cmd.SetOut(&stdout)
			require.NoError(t, cmd.ParseFlags(tt.args))
			require.NoError(t, cmd.RunE(cmd, []string{"1"}))

			assert.Empty(t, stderr.String())
			if tt.want == "" {
				assert.NotContains(t, stdout.String(), " logs from node ")
			} else {
				assert.True(t, strings.HasPrefix(stdout.String(), tt.want), stdout.String())
			}
			assert.Contains(t, stdout.String(), "training log")
		})
	}
}

func TestRunLogsPreservesSubmittedRunURL(t *testing.T) {
	srv := watchServer(t, "SUCCESS")
	var buf bytes.Buffer
	ctx := cmdctx.SetWorkspaceClient(cmdio.MockDiscard(t.Context()), newTestWorkspaceClient(t, srv.URL))
	cmd := withOutput(&cobra.Command{}, flags.OutputText)
	cmd.SetContext(ctx)
	cmd.SetOut(&buf)
	runURL := srv.URL + "/jobs/runs/777?o=42"

	err := runLogs(ctx, cmd, logRequest{runID: 777, runURL: runURL, attempt: -1, tailLines: -1})
	require.NoError(t, err)
	assert.True(t, strings.HasSuffix(buf.String(), "\n\nView job run at: "+runURL+"\n"), buf.String())
}

// lateIndexedRunServer serves a run that ended endedAgo ago. Its first tail read
// misses a record that Bricklens indexes late; later reads include it.
func lateIndexedRunServer(t *testing.T, endedAgo time.Duration, logReads *int) *httptest.Server {
	t.Helper()
	end := time.Now().Add(-endedAgo).UnixMilli()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/logs"):
			*logReads++
			if *logReads == 1 {
				_, _ = w.Write([]byte(`{"log_records":[{"record_id":"b","time_unix_nano":20000000000,"body":"epoch 2"},{"record_id":"a","time_unix_nano":10000000000,"body":"epoch 1"}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"log_records":[{"record_id":"b","time_unix_nano":20000000000,"body":"epoch 2"},{"record_id":"late","time_unix_nano":15000000000,"body":"epoch 1.5"},{"record_id":"a","time_unix_nano":10000000000,"body":"epoch 1"}]}`))
		case r.URL.Path == "/api/2.2/jobs/runs/get":
			fmt.Fprintf(w, `{"run_id":1,"start_time":10000,"end_time":%d,"state":{"life_cycle_state":"TERMINATED","result_state":"SUCCESS"},"tasks":[{"run_id":2,"attempt_number":0}]}`, end)
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// snapshotRunServer serves a terminal run whose successive log reads return
// snapshots in order, repeating the last one.
func snapshotRunServer(t *testing.T, runJSON string, snapshots []string, logReads *int) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/logs"):
			_, _ = w.Write([]byte(snapshots[min(*logReads, len(snapshots)-1)]))
			*logReads++
		case r.URL.Path == "/api/2.2/jobs/runs/get":
			_, _ = w.Write([]byte(runJSON))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func runLogsCommand(t *testing.T, srvURL string, args ...string) string {
	t.Helper()
	var buf bytes.Buffer
	ctx := cmdio.InContext(t.Context(), cmdio.NewIO(t.Context(), flags.OutputText, nil, &buf, &buf, "", ""))
	ctx = cmdctx.SetWorkspaceClient(ctx, newTestWorkspaceClient(t, srvURL))
	cmd := withOutput(newLogsCommand(), flags.OutputText)
	cmd.SetContext(ctx)
	cmd.SetOut(&buf)
	require.NoError(t, cmd.ParseFlags(args[1:]))
	require.NoError(t, cmd.RunE(cmd, args[:1]))
	return buf.String()
}

func TestLogsJustEndedFullTailSettlesOnRecordIdentity(t *testing.T) {
	original := bricklensPollInterval
	bricklensPollInterval = time.Millisecond
	t.Cleanup(func() { bricklensPollInterval = original })

	rec := func(id string, sec int) string {
		return fmt.Sprintf(`{"record_id":%q,"time_unix_nano":%d,"body":%q}`, id, sec*1_000_000_000, id)
	}
	page := func(recs ...string) string { return `{"log_records":[` + strings.Join(recs, ",") + `]}` }
	// A full --tail 2 window shifts as late records arrive without changing length.
	snapshots := []string{
		page(rec("B", 20), rec("A", 10)),
		page(rec("C", 30), rec("B", 20)),
		page(rec("D", 40), rec("C", 30)),
	}
	runJSON := fmt.Sprintf(`{"run_id":1,"start_time":10000,"end_time":%d,"state":{"life_cycle_state":"TERMINATED","result_state":"SUCCESS"},"tasks":[{"run_id":2,"attempt_number":0}]}`, time.Now().Add(-5*time.Second).UnixMilli())
	var logReads int
	srv := snapshotRunServer(t, runJSON, snapshots, &logReads)

	assert.Equal(t, "C\nD\n", runLogsCommand(t, srv.URL, "1", "--tail", "2"))
}

func TestLogsPastRetrySkipsSettleWhenOnlyRunJustEnded(t *testing.T) {
	original := bricklensPollInterval
	bricklensPollInterval = time.Millisecond
	t.Cleanup(func() { bricklensPollInterval = original })

	now := time.Now()
	// Attempt 0 ended an hour ago; attempt 1 (and so the run) just ended.
	runJSON := fmt.Sprintf(`{"run_id":1,"start_time":10000,"end_time":%d,"state":{"life_cycle_state":"TERMINATED","result_state":"SUCCESS"},"tasks":[{"run_id":2,"attempt_number":0,"end_time":%d},{"run_id":3,"attempt_number":1,"end_time":%d}]}`,
		now.Add(-5*time.Second).UnixMilli(), now.Add(-time.Hour).UnixMilli(), now.Add(-5*time.Second).UnixMilli())
	var logReads int
	srv := snapshotRunServer(t, runJSON, []string{`{"log_records":[{"record_id":"a","time_unix_nano":20000000000,"body":"retry 0 log"}]}`}, &logReads)

	assert.Equal(t, "retry 0 log\n", runLogsCommand(t, srv.URL, "1", "--retry", "0"))
	assert.Equal(t, 1, logReads, "a past attempt that ended long ago is read once")
}

func TestLogsJustEndedRunWaitsForLateRecords(t *testing.T) {
	original := bricklensPollInterval
	bricklensPollInterval = time.Millisecond
	t.Cleanup(func() { bricklensPollInterval = original })

	for _, tc := range []struct {
		name     string
		endedAgo time.Duration
		want     string
	}{
		{"just ended", 5 * time.Second, "epoch 1\nepoch 1.5\nepoch 2\n"},
		// An old run's index has settled, so it gets a single read.
		{"ended long ago", time.Hour, "epoch 1\nepoch 2\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logReads int
			srv := lateIndexedRunServer(t, tc.endedAgo, &logReads)
			var buf bytes.Buffer
			ctx := cmdio.InContext(t.Context(), cmdio.NewIO(t.Context(), flags.OutputText, nil, &buf, &buf, "", ""))
			ctx = cmdctx.SetWorkspaceClient(ctx, newTestWorkspaceClient(t, srv.URL))
			cmd := withOutput(newLogsCommand(), flags.OutputText)
			cmd.SetContext(ctx)
			cmd.SetOut(&buf)

			require.NoError(t, cmd.RunE(cmd, []string{"1"}))
			assert.Equal(t, tc.want, buf.String())
		})
	}
}

// A request the service rejects is not retryable in the envelope, as its exit code says.
func TestLogsRunRejectedJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/2.2/jobs/runs/get" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error_code":"INVALID_PARAMETER_VALUE","message":"bad request"}`))
			return
		}
		_, _ = w.Write([]byte(`{"userName":"u@example.com"}`))
	}))
	t.Cleanup(srv.Close)
	var buf bytes.Buffer
	ctx := cmdio.InContext(t.Context(), cmdio.NewIO(t.Context(), flags.OutputJSON, nil, &buf, &buf, "", ""))
	ctx = cmdctx.SetWorkspaceClient(ctx, newTestWorkspaceClient(t, srv.URL))
	cmd := withOutput(&cobra.Command{}, flags.OutputJSON)
	cmd.SetContext(ctx)

	err := runLogs(ctx, cmd, logRequest{runID: 5, attempt: -1, tailLines: -1, jsonOutput: true})
	var got errorEnvelope
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	assert.Equal(t, "PERMANENT", got.Error.Kind)
	assert.False(t, got.Error.Retryable)
	assert.Equal(t, exitcode.Rejected, root.ExitStatus(err))
}

// A run the service does not know exits 5 on the first lookup.
func TestLogsRunNotFoundExitsRejected(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/2.2/jobs/runs/get" {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error_code":"RESOURCE_DOES_NOT_EXIST","message":"Run 5 does not exist."}`))
			return
		}
		_, _ = w.Write([]byte(`{"userName":"u@example.com"}`))
	}))
	t.Cleanup(srv.Close)
	for _, out := range []flags.Output{flags.OutputText, flags.OutputJSON} {
		var buf bytes.Buffer
		ctx := cmdio.InContext(t.Context(), cmdio.NewIO(t.Context(), out, nil, &buf, &buf, "", ""))
		ctx = cmdctx.SetWorkspaceClient(ctx, newTestWorkspaceClient(t, srv.URL))
		cmd := withOutput(&cobra.Command{}, out)
		cmd.SetContext(ctx)
		err := runLogs(ctx, cmd, logRequest{runID: 5, attempt: -1, tailLines: -1, jsonOutput: out == flags.OutputJSON})
		assert.Equal(t, exitcode.Rejected, root.ExitStatus(err), out)

	}
}

// A run that disappears while --follow streams its logs exits 5: the status refresh gets the 404.
func TestLogsFollowRunNotFoundOnRefreshExitsRejected(t *testing.T) {
	original := bricklensPollInterval
	bricklensPollInterval = time.Millisecond
	t.Cleanup(func() { bricklensPollInterval = original })

	var getRunHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/2.2/jobs/runs/get":
			if getRunHits.Add(1) == 1 {
				_, _ = w.Write([]byte(`{"run_id":5,"state":{"life_cycle_state":"RUNNING"},"tasks":[{"run_id":456}]}`))
				return
			}
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error_code":"RESOURCE_DOES_NOT_EXIST","message":"Run 5 does not exist."}`))
		case strings.HasSuffix(r.URL.Path, "/logs"):
			_, _ = w.Write([]byte(`{"log_records":[]}`))
		default:
			_, _ = w.Write([]byte(`{"userName":"u@example.com"}`))
		}
	}))
	t.Cleanup(srv.Close)

	var buf bytes.Buffer
	ctx := cmdio.InContext(t.Context(), cmdio.NewIO(t.Context(), flags.OutputText, nil, &buf, &buf, "", ""))
	ctx = cmdctx.SetWorkspaceClient(ctx, newTestWorkspaceClient(t, srv.URL))
	cmd := withOutput(newLogsCommand(), flags.OutputText)
	cmd.SetContext(ctx)
	cmd.SetOut(&buf)
	require.NoError(t, cmd.Flags().Set("follow", "true"))

	err := cmd.RunE(cmd, []string{"5"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "run 5 not found")
	assert.Greater(t, getRunHits.Load(), int32(1), "the refresh, not the first lookup, got the 404")
	assert.Equal(t, exitcode.Rejected, root.ExitStatus(err))
}
