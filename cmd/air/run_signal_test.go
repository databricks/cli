//go:build unix

// These tests re-exec the test binary and send SIGINT, which os.Process.Signal
// does not support on Windows.
package aircmd

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/databricks/cli/cmd/root"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// notifyInterrupt flips signal dispositions process-wide, so the second-signal
// behavior can only be observed in a real child process where the test binary's
// own handlers don't mask it. Go resets dispositions to SIG_DFL across exec.
const (
	signalChildEnv    = "TEST_AIR_SIGNAL_CHILD"
	logStreamChildEnv = "TEST_AIR_LOG_STREAM_CHILD"
)

func init() {
	runTestHelper = runSignalChild
}

// runSignalChild runs the CLI or the second-signal probe in a child process.
func runSignalChild() {
	switch {
	case os.Getenv(logStreamChildEnv) != "":
		//nolint:gocritic
		ctx := context.Background()
		tree := root.NewTree(ctx)
		spec := Spec
		spec.GroupID = ""
		tree.Add(spec)
		os.Exit(root.ExitStatus(tree.Execute(ctx, os.Args[3:])))
	case os.Getenv(signalChildEnv) == "":
		return
	}

	// It runs from TestMain, which has no *testing.T, so t.Context() is unavailable here.
	//nolint:gocritic
	ctx, stop := notifyInterrupt(context.Background())
	defer stop()

	// Stand in for a log stream still draining after the first Ctrl-C; the user
	// needs the escape hatch during this window.
	os.Stdout.WriteString("READY\n")
	<-ctx.Done()
	os.Stdout.WriteString("CANCELLED\n")
	time.Sleep(30 * time.Second)
	os.Stdout.WriteString("SURVIVED\n")
	os.Exit(0)
}

func TestJSONLogStreamInterrupt(t *testing.T) {
	const resume = "databricks air logs 777 --follow -o json"
	for _, tc := range []struct {
		name       string
		watch      bool
		event      string
		logOptions []string
		resume     string
		statusGets int32
	}{
		{
			name:       "watch during log fetch",
			watch:      true,
			event:      "logs",
			resume:     resume,
			statusGets: 1,
		},
		{
			name:       "watch during closing lookup after a failed run",
			watch:      true,
			event:      "closing-status",
			resume:     resume,
			statusGets: 2,
		},
		{
			name:       "follow during status lookup preserves explicit defaults",
			event:      "status",
			logOptions: []string{"--node", "0", "--retry", "-1"},
			resume:     resume + " --node 0 --retry -1",
			statusGets: 1,
		},
		{
			name:       "follow during the credential check after a status error",
			event:      "status-auth",
			resume:     resume,
			statusGets: 1,
		},
		{
			name:       "follow completed run during MLflow log download",
			event:      "mlflow-download",
			resume:     resume,
			statusGets: 2,
		},
		{
			name:       "follow during MLflow task output lookup after run terminates",
			event:      "mlflow-transition",
			logOptions: []string{"--node", "1", "--retry", "0"},
			resume:     resume + " --node 1 --retry 0",
			statusGets: 4,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := newLogStreamSignalServer(t, tc.event)
			stdout, stderr, exit := runLogStreamChild(t, fake, tc.watch, tc.logOptions, true)
			assert.Equal(t, 1, exit, stderr)
			assert.Empty(t, stderr)
			assert.Equal(t, tc.statusGets, fake.statusGets.Load(), "interruption should end remote reads")
			assert.Zero(t, fake.cancels.Load(), "interruption should leave the remote run alone")
			lines := strings.Split(strings.TrimSpace(stdout), "\n")
			for _, line := range lines {
				require.True(t, json.Valid([]byte(line)), "invalid JSONL record %q in %s", line, stdout)
			}
			if tc.watch {
				var submitted submittedEvent
				require.NoError(t, json.Unmarshal([]byte(lines[0]), &submitted))
				assert.Equal(t, "SUBMITTED", submitted.Type)
				assert.Equal(t, "777", submitted.RunID)
				assert.Contains(t, submitted.DashboardURL, "/jobs/runs/777")
				assert.Equal(t, int32(1), fake.submits.Load())
			} else {
				assert.Zero(t, fake.submits.Load())
			}
			if tc.event == "logs" || tc.event == "closing-status" {
				assert.Contains(t, stdout, `"line":"step 1"`)
			}
			if tc.event == "closing-status" {
				assert.Contains(t, stdout, `"status":"FAILED"`)
			}
			if tc.event == "mlflow-download" || tc.event == "mlflow-transition" {
				assert.NotContains(t, stdout, "No logs available")
			}
			var interrupted errorEnvelope
			require.NoError(t, json.Unmarshal([]byte(lines[len(lines)-1]), &interrupted))
			assert.Equal(t, 1, interrupted.V)
			assert.Equal(t, "INTERRUPTED", interrupted.Error.Code)
			assert.False(t, interrupted.Error.Retryable)
			assert.Equal(t, "777", interrupted.Error.RunID)
			assert.Equal(t, tc.resume+" -p 'team profile'", interrupted.Error.ResumeCommand)
			assert.Contains(t, interrupted.Error.Message, "Stopped streaming logs for run 777 locally.")
			assert.Contains(t, interrupted.Error.Message, interrupted.Error.ResumeCommand)
		})
	}
}

func TestJSONLogStreamFetchFailure(t *testing.T) {
	fake := newLogStreamSignalServer(t, "failure")
	stdout, stderr, exit := runLogStreamChild(t, fake, true, nil, false)
	assert.Equal(t, 1, exit, stderr)
	assert.Empty(t, stderr)
	assert.Equal(t, int32(1), fake.logGets.Load())
	assert.Zero(t, fake.cancels.Load())
	assert.Contains(t, stdout, `"code": "NOT_FOUND"`)
	assert.NotContains(t, stdout, "INTERRUPTED")
	assert.Contains(t, stdout, `"status":"RUNNING"`)
	assert.Equal(t, int32(2), fake.statusGets.Load(), "watch still emits its closing status")
}

type logStreamSignalServer struct {
	*httptest.Server
	inFlight                              chan struct{}
	submits, cancels, statusGets, logGets atomic.Int32
}

func newLogStreamSignalServer(t *testing.T, event string) *logStreamSignalServer {
	t.Helper()
	fake := &logStreamSignalServer{inFlight: make(chan struct{})}
	fake.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		block := func() {
			close(fake.inFlight)
			<-r.Context().Done()
		}
		switch r.URL.Path {
		case "/.well-known/databricks-config":
			fmt.Fprintf(w, `{"workspace_id":"42","cloud":"aws","oidc_endpoint":"http://%s/oidc"}`, r.Host)
		case "/api/2.2/jobs/runs/submit":
			fake.submits.Add(1)
			fmt.Fprint(w, `{"run_id":777}`)
		case "/api/2.2/jobs/runs/cancel":
			fake.cancels.Add(1)
			fmt.Fprint(w, `{}`)
		case "/api/2.2/jobs/runs/get":
			assert.Equal(t, "777", r.URL.Query().Get("run_id"))
			count := fake.statusGets.Add(1)
			if event == "status-auth" {
				w.WriteHeader(http.StatusForbidden)
				fmt.Fprint(w, `{"error_code":"PERMISSION_DENIED","message":"run access denied"}`)
				return
			}
			if (count == 1 && event == "status") || (count == 2 && event == "closing-status") {
				block()
				return
			}
			state := `{"life_cycle_state":"RUNNING"}`
			const task = `{"run_id":778,"ai_runtime_task":{"deployments":[{"compute":{"accelerator_type":"GPU_8xH100","accelerator_count":16}}]}}`
			switch event {
			case "mlflow-download":
				state = `{"life_cycle_state":"TERMINATED","result_state":"SUCCESS"}`
			case "mlflow-transition":
				if count >= 3 {
					state = `{"life_cycle_state":"TERMINATED","result_state":"SUCCESS"}`
				}
			case "closing-status":
				state = `{"life_cycle_state":"TERMINATED","result_state":"FAILED"}`
			}
			fmt.Fprintf(w, `{"run_id":777,"start_time":1700000000000,"state":%s,"tasks":[%s]}`, state, task)
		case "/api/2.0/preview/scim/v2/Me":
			if event == "status-auth" {
				block()
				return
			}
			fmt.Fprint(w, `{"userName":"user@example.test","workspace_id":42}`)
		case "/api/2.0/ai-training/workflows/by-run-id/777/logs":
			count := fake.logGets.Add(1)
			switch event {
			case "failure":
				w.WriteHeader(http.StatusGone)
				fmt.Fprint(w, `{"error_code":"RESOURCE_DOES_NOT_EXIST","message":"log source was removed"}`)
				return
			case "mlflow-download", "mlflow-transition":
				w.WriteHeader(http.StatusForbidden)
				fmt.Fprint(w, `{"error_code":"FEATURE_DISABLED","message":"log source is unavailable"}`)
				return
			}
			if count == 2 {
				block()
				return
			}
			page := `{"log_records":[{"time_unix_nano":1700000001000000000,"body":"step 1"}]`
			if event == "logs" {
				// Block the second page after watch has emitted a log line.
				page += `,"next_page_token":"second"`
			}
			fmt.Fprint(w, page+"}")
		case "/api/2.2/jobs/runs/get-output":
			assert.Equal(t, "778", r.URL.Query().Get("run_id"))
			if event == "mlflow-transition" && fake.statusGets.Load() >= 4 {
				block()
				return
			}
			if event == "mlflow-transition" {
				fmt.Fprint(w, `{}`)
				return
			}
			fmt.Fprint(w, `{"ai_runtime_task_output":{"mlflow_experiment_id":"exp1","mlflow_run_id":"run1"}}`)
		case "/api/2.0/mlflow/artifacts/list":
			if r.URL.Query().Get("path") == "logs" {
				fmt.Fprint(w, `{"files":[{"path":"logs/node_0","is_dir":true}]}`)
				return
			}
			fmt.Fprint(w, `{"files":[{"path":"logs/node_0/logs-0.chunk.txt","file_size":12}]}`)
		case "/api/2.0/mlflow/artifacts/credentials-for-read":
			fmt.Fprintf(w, `{"credential_infos":[{"signed_uri":"http://%s/chunk"}]}`, r.Host)
		case "/chunk":
			block()
		default:
			fmt.Fprint(w, `{"userName":"user@example.test","workspace_id":42}`)
		}
	}))
	t.Cleanup(fake.Close)
	return fake
}

func runLogStreamChild(t *testing.T, fake *logStreamSignalServer, watch bool, logOptions []string, interrupt bool) (stdout, stderr string, exit int) {
	t.Helper()
	dir := t.TempDir()
	profiles := filepath.Join(dir, ".databrickscfg")
	require.NoError(t, os.WriteFile(profiles, []byte("[team profile]\nhost = "+fake.URL+"\ntoken = test-token\n"), 0o600))
	args := []string{"-test.run=^$", "--", "air"}
	if watch {
		args = append(args, "run", "--watch", "-f", writeConfigFile(t, "run.yaml", minimalConfig))
	} else {
		args = append(args, "logs", "777", "--follow")
		args = append(args, logOptions...)
	}
	args = append(args, "-o", "json", "-p", "team profile")
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), logStreamChildEnv+"=1", "DATABRICKS_CONFIG_FILE="+profiles, "DATABRICKS_CLI_DISABLE_TELEMETRY=1")
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	require.NoError(t, cmd.Start())
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	if interrupt {
		select {
		case <-fake.inFlight:
			require.NoError(t, cmd.Process.Signal(os.Interrupt))
		case err := <-done:
			t.Fatalf("CLI exited before reaching the blocked request: %v\n%s\n%s", err, out.String(), errOut.String())
		case <-ctx.Done():
			t.Fatal("CLI never reached the blocked request")
		}
	}
	err := <-done
	var exitErr *exec.ExitError
	require.ErrorAs(t, err, &exitErr)
	require.NoError(t, ctx.Err(), "CLI failed to unwind after the request")
	return out.String(), errOut.String(), exitErr.ExitCode()
}

// TestNotifyInterruptSecondSignalStillKills is the regression test for the
// escape hatch: signal.NotifyContext disables the default SIGINT disposition
// process-wide, so relaying only the first signal would leave the user unable to
// abort. The first Ctrl-C must cancel the context (so handleWatchResult prints
// resume guidance), and the second must terminate the process outright.
func TestNotifyInterruptSecondSignalStillKills(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=TestNotifyInterruptSecondSignalStillKills")
	cmd.Env = append(os.Environ(), signalChildEnv+"=1")
	stdout, err := cmd.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, cmd.Start())
	t.Cleanup(func() { _ = cmd.Process.Kill() })

	lines := make(chan string, 8)
	go func() {
		sc := bufio.NewScanner(stdout)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	await := func(want string) bool {
		deadline := time.After(30 * time.Second)
		for {
			select {
			case l, ok := <-lines:
				if !ok {
					return false
				}
				if strings.Contains(l, want) {
					return true
				}
			case <-deadline:
				return false
			}
		}
	}

	require.True(t, await("READY"), "child never started")
	require.NoError(t, cmd.Process.Signal(os.Interrupt))
	require.True(t, await("CANCELLED"), "first interrupt did not cancel the context")

	// The second interrupt must reach the default disposition and kill the child
	// rather than being buffered and dropped by the handler.
	require.NoError(t, cmd.Process.Signal(os.Interrupt))
	waitErr := make(chan error, 1)
	go func() { waitErr <- cmd.Wait() }()
	select {
	case err := <-waitErr:
		// Killed by the signal, so a non-nil (non-exit-zero) error.
		assert.Error(t, err, "child should die by signal, not exit cleanly")
	case <-time.After(15 * time.Second):
		t.Fatal("second interrupt was swallowed: the user has no way to abort a hung stream")
	}
}
