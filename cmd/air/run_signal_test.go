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
	"sync"
	"testing"
	"time"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/flags"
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

const (
	signalRunStatusPath = "/api/2.2/jobs/runs/get"
	signalRunOutputPath = "/api/2.2/jobs/runs/get-output"
	signalRunSubmitPath = "/api/2.2/jobs/runs/submit"
	signalRunCancelPath = "/api/2.2/jobs/runs/cancel"
	signalRunLogsPath   = "/api/2.0/ai-training/workflows/by-run-id/777/logs"
	signalUserPath      = "/api/2.0/preview/scim/v2/Me"
)

type logStreamReply struct {
	body             string
	status           int
	waitForInterrupt bool
}

func logStreamRunReply(lifecycle, result string) logStreamReply {
	return logStreamReply{body: fmt.Sprintf(`{"run_id":777,"start_time":1700000000000,"state":{"life_cycle_state":%q,"result_state":%q},"tasks":[{"run_id":778,"ai_runtime_task":{"deployments":[{"compute":{"accelerator_type":"GPU_8xH100","accelerator_count":16}}]}}]}`, lifecycle, result)}
}

func TestLogStreamInterrupt(t *testing.T) {
	const resume = "databricks air logs 777 --follow -o json"
	const logLine = `{"time_unix_nano":1700000001000000000,"body":"step 1"}`
	running := logStreamRunReply("RUNNING", "")
	failed := logStreamRunReply("TERMINATED", "FAILED")
	completed := logStreamRunReply("TERMINATED", "SUCCESS")
	block := logStreamReply{waitForInterrupt: true}
	fallback := logStreamReply{
		status: http.StatusForbidden,
		body:   `{"error_code":"FEATURE_DISABLED","message":"log source is unavailable"}`,
	}
	downloadReplies := map[string][]logStreamReply{
		signalRunStatusPath: {completed, completed},
		signalRunLogsPath:   {fallback},
		"/chunk":            {block},
	}
	for _, tc := range []struct {
		name       string
		watch      bool
		output     flags.Output
		replies    map[string][]logStreamReply
		logOptions []string
		resume     string
		wantOutput []string
	}{
		{
			name:   "watch during log fetch",
			watch:  true,
			output: flags.OutputJSON,
			replies: map[string][]logStreamReply{
				signalRunStatusPath: {running},
				signalRunLogsPath:   {{body: `{"log_records":[` + logLine + `],"next_page_token":"second"}`}, block},
			},
			resume:     resume,
			wantOutput: []string{`"line":"step 1"`},
		},
		{
			name:   "watch during closing lookup after a failed run",
			watch:  true,
			output: flags.OutputJSON,
			replies: map[string][]logStreamReply{
				signalRunStatusPath: {failed, block},
				signalRunLogsPath:   {{body: `{"log_records":[` + logLine + `]}`}},
			},
			resume:     resume,
			wantOutput: []string{`"line":"step 1"`, `"status":"FAILED"`},
		},
		{
			name:   "follow during status lookup preserves explicit defaults",
			output: flags.OutputJSON,
			replies: map[string][]logStreamReply{
				signalRunStatusPath: {block},
			},
			logOptions: []string{"--node", "0", "--retry", "-1"},
			resume:     resume + " --node 0 --retry -1",
		},
		{
			name:   "follow during the credential check after a status error",
			output: flags.OutputJSON,
			replies: map[string][]logStreamReply{
				signalRunStatusPath: {{
					status: http.StatusForbidden,
					body:   `{"error_code":"PERMISSION_DENIED","message":"run access denied"}`,
				}},
				signalUserPath: {block},
			},
			resume: resume,
		},
		{
			name:    "follow completed run during MLflow log download",
			output:  flags.OutputJSON,
			replies: downloadReplies,
			resume:  resume,
		},
		{
			name:   "follow during MLflow task output lookup after run terminates",
			output: flags.OutputJSON,
			replies: map[string][]logStreamReply{
				signalRunStatusPath: {running, running, completed, completed},
				signalRunLogsPath:   {fallback},
				signalRunOutputPath: {{body: `{}`}, block},
			},
			logOptions: []string{"--node", "1", "--retry", "0"},
			resume:     resume + " --node 1 --retry 0",
		},
		{
			name:    "text follow completed run during MLflow log download",
			output:  flags.OutputText,
			replies: downloadReplies,
			resume:  "databricks air logs 777 --follow",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := newLogStreamSignalServer(t, tc.replies)
			stdout, stderr, exit := runLogStreamChild(t, fake, tc.watch, tc.output, tc.logOptions, true)
			assert.Equal(t, 1, exit, stderr)
			assert.Empty(t, stderr)
			assert.Equal(t, len(tc.replies[signalRunStatusPath]), fake.requestCount(signalRunStatusPath))
			assert.Zero(t, fake.requestCount(signalRunCancelPath), "interruption should leave the remote run alone")
			for _, want := range tc.wantOutput {
				assert.Contains(t, stdout, want)
			}
			assert.NotContains(t, stdout, "No logs available")
			resume := tc.resume + " -p 'team profile'"
			if tc.output == flags.OutputText {
				assert.Zero(t, fake.requestCount(signalRunSubmitPath))
				assert.Contains(t, stdout, "Streaming logs interrupted.")
				assert.Contains(t, stdout, "To resume streaming logs:\n"+resume)
				return
			}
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
				assert.Equal(t, 1, fake.requestCount(signalRunSubmitPath))
			} else {
				assert.Zero(t, fake.requestCount(signalRunSubmitPath))
			}
			var interrupted errorEnvelope
			require.NoError(t, json.Unmarshal([]byte(lines[len(lines)-1]), &interrupted))
			assert.Equal(t, 1, interrupted.V)
			assert.Equal(t, "INTERRUPTED", interrupted.Error.Code)
			assert.False(t, interrupted.Error.Retryable)
			assert.Equal(t, "777", interrupted.Error.RunID)
			assert.Equal(t, resume, interrupted.Error.ResumeCommand)
			assert.Contains(t, interrupted.Error.Message, "Stopped streaming logs for run 777 locally.")
			assert.Contains(t, interrupted.Error.Message, interrupted.Error.ResumeCommand)
		})
	}
}

func TestJSONLogStreamFetchFailure(t *testing.T) {
	running := logStreamRunReply("RUNNING", "")
	fake := newLogStreamSignalServer(t, map[string][]logStreamReply{
		signalRunStatusPath: {running, running},
		signalRunLogsPath: {{
			status: http.StatusGone,
			body:   `{"error_code":"RESOURCE_DOES_NOT_EXIST","message":"log source was removed"}`,
		}},
	})
	stdout, stderr, exit := runLogStreamChild(t, fake, true, flags.OutputJSON, nil, false)
	assert.Equal(t, 1, exit, stderr)
	assert.Empty(t, stderr)
	assert.Equal(t, 1, fake.requestCount(signalRunLogsPath))
	assert.Zero(t, fake.requestCount(signalRunCancelPath))
	assert.Contains(t, stdout, `"code": "NOT_FOUND"`)
	assert.NotContains(t, stdout, "INTERRUPTED")
	assert.Contains(t, stdout, `"status":"RUNNING"`)
	assert.Equal(t, 2, fake.requestCount(signalRunStatusPath), "watch still emits its closing status")
}

type logStreamSignalServer struct {
	*httptest.Server
	inFlight chan struct{}
	mu       sync.Mutex
	requests map[string]int
}

func (s *logStreamSignalServer) requestCount(path string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.requests[path]
}

func newLogStreamSignalServer(t *testing.T, replies map[string][]logStreamReply) *logStreamSignalServer {
	t.Helper()
	fake := &logStreamSignalServer{
		inFlight: make(chan struct{}),
		requests: make(map[string]int),
	}
	fake.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		path := r.URL.Path
		fake.mu.Lock()
		index := fake.requests[path]
		fake.requests[path]++
		fake.mu.Unlock()

		switch path {
		case signalRunStatusPath:
			assert.Equal(t, "777", r.URL.Query().Get("run_id"))
		case signalRunOutputPath:
			assert.Equal(t, "778", r.URL.Query().Get("run_id"))
		}

		if scripted, ok := replies[path]; ok {
			if index >= len(scripted) {
				t.Errorf("unexpected request %d for %s", index+1, path)
				http.Error(w, "unexpected request", http.StatusBadRequest)
				return
			}
			reply := scripted[index]
			if reply.waitForInterrupt {
				close(fake.inFlight)
				<-r.Context().Done()
				return
			}
			if reply.status != 0 {
				w.WriteHeader(reply.status)
			}
			fmt.Fprint(w, reply.body)
			return
		}

		switch path {
		case "/.well-known/databricks-config":
			fmt.Fprintf(w, `{"workspace_id":"42","cloud":"aws","oidc_endpoint":"http://%s/oidc"}`, r.Host)
		case signalRunSubmitPath:
			fmt.Fprint(w, `{"run_id":777}`)
		case signalRunCancelPath:
			fmt.Fprint(w, `{}`)
		case signalRunOutputPath:
			fmt.Fprint(w, `{"ai_runtime_task_output":{"mlflow_experiment_id":"exp1","mlflow_run_id":"run1"}}`)
		case "/api/2.0/mlflow/artifacts/list":
			if r.URL.Query().Get("path") == "logs" {
				fmt.Fprint(w, `{"files":[{"path":"logs/node_0","is_dir":true}]}`)
				return
			}
			fmt.Fprint(w, `{"files":[{"path":"logs/node_0/logs-0.chunk.txt","file_size":12}]}`)
		case "/api/2.0/mlflow/artifacts/credentials-for-read":
			fmt.Fprintf(w, `{"credential_infos":[{"signed_uri":"http://%s/chunk"}]}`, r.Host)
		default:
			fmt.Fprint(w, `{"userName":"user@example.test","workspace_id":42}`)
		}
	}))
	t.Cleanup(fake.Close)
	return fake
}

func runLogStreamChild(t *testing.T, fake *logStreamSignalServer, watch bool, output flags.Output, logOptions []string, interrupt bool) (stdout, stderr string, exit int) {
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
	args = append(args, "-o", string(output), "-p", "team profile")
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		logStreamChildEnv+"=1",
		"DATABRICKS_CONFIG_FILE="+profiles,
		"DATABRICKS_CLI_DISABLE_TELEMETRY=1",
		"DATABRICKS_CLI_DISABLE_AGENT_FEATURES=1",
	)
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
	require.ErrorAs(t, err, &exitErr, "stdout:\n%s\nstderr:\n%s", out.String(), errOut.String())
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
