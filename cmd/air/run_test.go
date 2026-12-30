package aircmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/cli/libs/auth/u2m"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/exitcode"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/testserver"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type submitRequestCounts struct {
	runGet       atomic.Int32
	runGetOutput atomic.Int32
}

// submitServer serves a non-watch `air run` submit. It records any post-submit
// run lookups so tests can assert that the command returns without MLflow polling.
// Everything except runs/submit gets a permissive stub.
func submitServer(t *testing.T) (*httptest.Server, *submitRequestCounts) {
	t.Helper()
	counts := &submitRequestCounts{}
	runGet := `{"run_id": 555, "tasks": [{"run_id": 556, "attempt_number": 0}]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/jobs/runs/submit"):
			_, _ = w.Write([]byte(`{"run_id": 555}`))
		case r.URL.Path == "/api/2.2/jobs/runs/get":
			counts.runGet.Add(1)
			_, _ = w.Write([]byte(runGet))
		case r.URL.Path == "/api/2.2/jobs/runs/get-output":
			counts.runGetOutput.Add(1)
			_, _ = w.Write([]byte(`{"ai_runtime_task_output": {"mlflow_experiment_id": "exp1", "mlflow_run_id": "run1"}}`))
		default:
			_, _ = w.Write([]byte(`{"userName": "u@example.com", "workspace_id": 1}`))
		}
	}))
	t.Cleanup(srv.Close)
	return srv, counts
}

func runSubmitCmd(t *testing.T, out flags.Output, buf *bytes.Buffer, srvURL string) error {
	return runSubmitCmdWithProfile(t, out, buf, srvURL, "")
}

func runSubmitCmdWithProfile(t *testing.T, out flags.Output, buf *bytes.Buffer, srvURL, profile string) error {
	t.Helper()
	cfgPath := writeConfigFile(t, "run.yaml", minimalConfig)
	cmd := withOutput(newRunCommand(true), out)
	require.NoError(t, cmd.Flags().Set("file", cfgPath))

	ctx := cmdio.InContext(t.Context(), cmdio.NewIO(t.Context(), out, nil, buf, buf, "", ""))
	w := newTestWorkspaceClient(t, srvURL)
	w.Config.Profile = profile
	ctx = cmdctx.SetWorkspaceClient(ctx, w)
	cmd.SetContext(ctx)
	cmd.SetOut(buf)
	return cmd.RunE(cmd, nil)
}

func TestRunSubmitTextOutput(t *testing.T) {
	var buf bytes.Buffer
	srv, counts := submitServer(t)
	err := runSubmitCmd(t, flags.OutputText, &buf, srv.URL)
	require.NoError(t, err)

	out := buf.String()
	assert.Contains(t, out, "Submitting experiment: my-run")
	assert.Contains(t, out, "Submitted workload with Job Run ID: 555")
	assert.Contains(t, out, "View job run at: ")
	assert.Contains(t, out, "/jobs/runs/555")
	assert.Contains(t, out, "Tip: use --watch when submitting a run to stream logs to your terminal.")
	assert.Contains(t, out, "Stream logs after submission using:")
	assert.Contains(t, out, "databricks air logs 555 --follow")
	assert.NotContains(t, out, "View MLflow run at:")
	assert.Zero(t, counts.runGet.Load(), "bare submission must not poll runs/get")
	assert.Zero(t, counts.runGetOutput.Load(), "bare submission must not poll runs/get-output")
}

func TestWarnExperimentalContainers(t *testing.T) {
	var stdout, stderr bytes.Buffer
	ctx := cmdio.InContext(t.Context(), cmdio.NewIO(t.Context(), flags.OutputText, nil, &stdout, &stderr, "", ""))

	warnExperimentalContainers(ctx, &runConfig{})
	assert.Empty(t, stderr.String())

	warnExperimentalContainers(ctx, &runConfig{Containers: []containerConfig{{Name: "inference"}}})
	assert.Equal(t, experimentalContainersWarning+"\n", stderr.String())
}

func TestRunSubmitTextOutputIncludesProfileInLogsCommand(t *testing.T) {
	var buf bytes.Buffer
	srv, _ := submitServer(t)
	err := runSubmitCmdWithProfile(t, flags.OutputText, &buf, srv.URL, "team profile")
	require.NoError(t, err)

	assert.Contains(t, buf.String(), "databricks air logs 555 --follow -p 'team profile'")
}

func TestAirLogsCommand(t *testing.T) {
	assert.Equal(t, "databricks air logs 123 --follow", airLogsCommand("", "123"))
	assert.Equal(t, "databricks air logs 123 --follow -p profile-name", airLogsCommand("profile-name", "123"))
	assert.Equal(t, "databricks air logs 123 --follow -p 'team profile'", airLogsCommand("team profile", "123"))
}

func TestAirGetCommand(t *testing.T) {
	assert.Equal(t, "databricks air get 123", airGetCommand("", "123"))
	assert.Equal(t, "databricks air get 123 -p profile-name", airGetCommand("profile-name", "123"))
	assert.Equal(t, "databricks air get 123 -p 'team profile'", airGetCommand("team profile", "123"))
}

func TestRunSubmitJSONStatusPending(t *testing.T) {
	var buf bytes.Buffer
	srv, _ := submitServer(t)
	err := runSubmitCmd(t, flags.OutputJSON, &buf, srv.URL)
	require.NoError(t, err)

	out := buf.String()
	assert.Contains(t, out, `"status": "PENDING"`)
	assert.Contains(t, out, `"run_id": "555"`)
	// JSON stdout stays a clean envelope stream — no human-readable submit lines.
	assert.NotContains(t, out, "Submitting experiment")
}

type dryRunRequest struct {
	method string
	path   string
	body   map[string]any
}

func dryRunServer(t *testing.T, response any, requests *[]dryRunRequest) *testserver.Server {
	t.Helper()
	server := testserver.New(t)
	if requests != nil {
		server.RequestCallback = func(req *testserver.Request) {
			request := dryRunRequest{method: req.Method, path: req.URL.Path}
			if req.URL.Path == validateConfigPath {
				require.NoError(t, json.Unmarshal(req.Body, &request.body))
			}
			*requests = append(*requests, request)
		}
	}
	server.Handle("POST", validateConfigPath, func(_ testserver.Request) any { return response })
	testserver.AddDefaultHandlers(server)
	t.Cleanup(server.Close)
	return server
}

type dryRunResult struct {
	stdout string
	stderr string
	err    error
}

func runDryRunCmd(t *testing.T, timeout time.Duration, output flags.Output, srvURL, config string, flagArgs ...string) dryRunResult {
	t.Helper()
	cfgPath := writeConfigFile(t, "run.yaml", config)
	cmd := withOutput(newRunCommandWithValidationTimeout(timeout, true), output)
	args := append([]string{"--file", cfgPath}, flagArgs...)
	require.NoError(t, cmd.ParseFlags(args))

	var stdout, stderr bytes.Buffer
	ctx := cmdio.InContext(t.Context(), cmdio.NewIO(t.Context(), output, nil, &stdout, &stderr, "", ""))
	w := newTestWorkspaceClient(t, srvURL)
	w.Config.RetryTimeoutSeconds = 5
	ctx = cmdctx.SetWorkspaceClient(ctx, w)
	cmd.SetContext(ctx)
	cmd.SetOut(&stdout)
	err := cmd.RunE(cmd, nil)
	return dryRunResult{stdout: stdout.String(), stderr: stderr.String(), err: err}
}

func TestRunDryRunValidatesBackendWithoutMutation(t *testing.T) {
	var requests []dryRunRequest
	srv := dryRunServer(t, validateConfigResponse{}, &requests)

	result := runDryRunCmd(t, dryRunValidationTimeout, flags.OutputText, srv.URL, minimalConfig, "--dry-run", "--idempotency-key", "flag-token")
	require.NoError(t, result.err)
	assert.Contains(t, result.stderr, " passed static and workspace validation; dependencies were not installed and code was not run. Not submitting.")
	assert.Contains(t, result.stderr, `Dry run: configuration for "my-run" (`)
	assert.Contains(t, result.stderr, "run.yaml) passed static")
	// Text mode prints the note to stderr only.
	assert.NotContains(t, result.stdout, "passed static")

	var validations []dryRunRequest
	for _, request := range requests {
		if request.path == validateConfigPath {
			validations = append(validations, request)
		}
		assert.Contains(t, []string{"/.well-known/databricks-config", "/api/2.0/preview/scim/v2/Me", validateConfigPath}, request.path,
			"dry-run must not make requests beyond authentication, user lookup, and validation")
		assert.True(t, request.method == http.MethodGet || request.path == validateConfigPath,
			"dry-run made unexpected %s request to %s", request.method, request.path)
	}
	require.Len(t, validations, 1)
	assert.Equal(t, http.MethodPost, validations[0].method)
	assert.Len(t, validations[0].body, 3)
	assert.Contains(t, validations[0].body, "task")
	assert.Contains(t, validations[0].body, "run_options")
	assert.Equal(t, map[string]any{"environment_version": "6"}, validations[0].body["environment"])
	task := validations[0].body["task"].(map[string]any)
	commandPath := task["deployments"].([]any)[0].(map[string]any)["command_path"].(string)
	assert.True(t, strings.HasPrefix(commandPath, "/Workspace/Users/tester@databricks.com/.air/cli_launch/my-run/my-run_"))
	assert.True(t, strings.HasSuffix(commandPath, "/command.sh"))
	runOptions := validations[0].body["run_options"].(map[string]any)
	assert.Equal(t, "flag-token", runOptions["idempotency_token"])
}

func TestRunDryRunLocalErrorsSkipWorkspaceValidation(t *testing.T) {
	var requests []dryRunRequest
	srv := dryRunServer(t, validateConfigResponse{}, &requests)
	config := minimalConfig + "max_retries: -1\ntimeout_minutes: 0\n"

	result := runDryRunCmd(t, dryRunValidationTimeout, flags.OutputText, srv.URL, config, "--dry-run")
	require.Error(t, result.err)
	assert.Contains(t, result.err.Error(), "max_retries must be >= 0")
	assert.Contains(t, result.err.Error(), "timeout_minutes must be >= 1")
	for _, request := range requests {
		// Creating the test client can trigger SDK discovery.
		assert.Equal(t, "/.well-known/databricks-config", request.path)
	}
}

func TestRunDryRunConfigValidationHasDeadline(t *testing.T) {
	requestCanceled := make(chan struct{}, 1)
	srv := testserver.New(t)
	srv.Handle("POST", validateConfigPath, func(req testserver.Request) any {
		<-req.Context.Done()
		requestCanceled <- struct{}{}
		return nil
	})
	testserver.AddDefaultHandlers(srv)
	t.Cleanup(srv.Close)

	result := runDryRunCmd(t, 100*time.Millisecond, flags.OutputText, srv.URL, minimalConfig, "--dry-run")
	require.Error(t, result.err)
	assert.Contains(t, result.err.Error(), "config validation unavailable: failed to validate config:")
	assert.Contains(t, result.err.Error(), "context deadline exceeded")
	assert.NotContains(t, result.stderr, "Dry run: configuration")
	select {
	case <-requestCanceled:
	case <-time.After(time.Second):
		require.Fail(t, "dry-run validation request context was not canceled")
	}
}

func TestRunDryRunRetriesUnavailableResponseOnce(t *testing.T) {
	for _, status := range []int{http.StatusTooManyRequests, http.StatusServiceUnavailable} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var requests []dryRunRequest
			srv := dryRunServer(t, testserver.Response{
				StatusCode: status,
				Body:       map[string]string{"error_code": "TEMPORARILY_UNAVAILABLE", "message": "try again"},
			}, &requests)

			result := runDryRunCmd(t, dryRunValidationTimeout, flags.OutputJSON, srv.URL, minimalConfig, "--dry-run")
			require.ErrorIs(t, result.err, root.ErrAlreadyPrinted)
			var got errorEnvelope
			require.NoError(t, json.Unmarshal([]byte(result.stdout), &got))
			assert.Equal(t, "VALIDATION_UNAVAILABLE", got.Error.Code)
			assert.Equal(t, "TRANSIENT", got.Error.Kind)
			assert.True(t, got.Error.Retryable)
			assert.Contains(t, got.Error.Message, "config validation unavailable")
			assert.NotContains(t, result.stdout, "DRY_RUN_OK")
			assert.Empty(t, result.stderr)

			validationRequests := 0
			for _, request := range requests {
				if request.path == validateConfigPath {
					validationRequests++
				}
			}
			assert.Equal(t, dryRunValidationMaxAttempts, validationRequests)
		})
	}
}

// Workspace-client setup failures that a retry can't fix must not be reported
// as retryable, while a transient failure while authenticating still is.
func TestRenderWorkspaceClientError(t *testing.T) {
	_, expiredLogin := auth.RewriteAuthError(t.Context(), "https://host.test", "", "dev", &u2m.InvalidRefreshTokenError{})
	tests := []struct {
		name      string
		err       error
		code      string
		retryable bool
	}{
		{"expired login", expiredLogin, "UNAUTHENTICATED", false},
		{"network", &url.Error{Op: "Get", URL: "https://host.test", Err: errors.New("connection refused")}, "INTERNAL_ERROR", true},
		{"account-only profile", root.ErrAccountOnlyProfile{}, "INVALID_ARGS", false},
		{"unknown profile", errors.New("resolve: .databrickscfg has no dev profile configured"), "INVALID_ARGS", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			ctx := cmdio.InContext(t.Context(), cmdio.NewIO(t.Context(), flags.OutputJSON, nil, &buf, &buf, "", ""))
			err := renderWorkspaceClientError(ctx, withOutput(&cobra.Command{}, flags.OutputJSON), tc.err)
			require.ErrorIs(t, err, root.ErrAlreadyPrinted)
			var got errorEnvelope
			require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
			assert.Equal(t, tc.code, got.Error.Code)
			assert.Equal(t, tc.retryable, got.Error.Retryable)
		})
	}
}

func TestRunDryRunValidatesIdempotencyTokenAfterWorkspaceValidation(t *testing.T) {
	var requests []dryRunRequest
	srv := dryRunServer(t, validateConfigResponse{}, &requests)
	tooLong := strings.Repeat("x", 65)

	result := runDryRunCmd(t, dryRunValidationTimeout, flags.OutputText, srv.URL, minimalConfig, "--dry-run", "--idempotency-key", tooLong)
	require.EqualError(t, result.err, "idempotency token must be 64 characters or less, got 65")

	var validations []dryRunRequest
	for _, request := range requests {
		if request.path == validateConfigPath {
			validations = append(validations, request)
		}
	}
	require.Len(t, validations, 1)
	runOptions := validations[0].body["run_options"].(map[string]any)
	assert.Equal(t, tooLong, runOptions["idempotency_token"])
}

func snapshotConfig(rootPath string) string {
	return minimalConfig + "code_source:\n  snapshot:\n    root_path: " + rootPath + "\n"
}

func TestRunDryRunReportsSnapshotFileCount(t *testing.T) {
	srv := dryRunServer(t, validateConfigResponse{}, nil)
	project := t.TempDir()
	writeRepoFile(t, project, "main.py", "print(1)\n")
	writeRepoFile(t, project, "src/model.py", "print(2)\n")

	result := runDryRunCmd(t, dryRunValidationTimeout, flags.OutputText, srv.URL, snapshotConfig(project), "--dry-run")
	require.NoError(t, result.err)
	assert.Contains(t, result.stderr, "code_source snapshot would include 2 file(s)")

	result = runDryRunCmd(t, dryRunValidationTimeout, flags.OutputJSON, srv.URL, snapshotConfig(project), "--dry-run")
	require.NoError(t, result.err)
	var got struct {
		Data runResult `json:"data"`
	}
	require.NoError(t, json.Unmarshal([]byte(result.stdout), &got))
	assert.Equal(t, "DRY_RUN_OK", got.Data.Status)
	assert.Contains(t, got.Data.Note, "run.yaml) passed static and workspace validation; dependencies were not installed and code was not run.")
	assert.True(t, strings.HasPrefix(got.Data.Note, `configuration for "my-run" (`))
	require.NotNil(t, got.Data.SnapshotFileCount)
	assert.Equal(t, 2, *got.Data.SnapshotFileCount)
}

func TestRunDryRunNoteMentionsOverrides(t *testing.T) {
	srv := dryRunServer(t, validateConfigResponse{}, nil)

	result := runDryRunCmd(t, dryRunValidationTimeout, flags.OutputJSON, srv.URL, minimalConfig, "--dry-run", "--override", "compute.num_accelerators=2")
	require.NoError(t, result.err)
	var got struct {
		Data runResult `json:"data"`
	}
	require.NoError(t, json.Unmarshal([]byte(result.stdout), &got))
	assert.Contains(t, got.Data.Note, "run.yaml with overrides) passed static and workspace validation; dependencies were not installed and code was not run.")
}

func TestRunDryRunRejectsEmptySnapshot(t *testing.T) {
	var requests []dryRunRequest
	srv := dryRunServer(t, validateConfigResponse{}, &requests)

	result := runDryRunCmd(t, dryRunValidationTimeout, flags.OutputText, srv.URL, snapshotConfig(ignoredProject(t)), "--dry-run")
	require.Error(t, result.err)
	assert.Contains(t, result.err.Error(), "ignored by git")
	assert.NotContains(t, result.stderr, "Dry run: configuration")
}

const expectedRecapHint = "Thank you for building AI with Databricks! See your 2026 recap: `databricks air recap2026`"

func pinRunClock(t *testing.T, now time.Time) {
	t.Helper()
	orig := runClock
	runClock = func() time.Time { return now }
	t.Cleanup(func() { runClock = orig })
}

// runSubmitSplitStreams runs a non-watch `air run` and returns stdout and stderr
// separately, so tests can tell which stream the hint went to.
func runSubmitSplitStreams(t *testing.T, out flags.Output) (stdout, stderr string) {
	t.Helper()
	srv, _ := submitServer(t)
	cmd := withOutput(newRunCommand(true), out)
	require.NoError(t, cmd.Flags().Set("file", writeConfigFile(t, "run.yaml", minimalConfig)))

	var outBuf, errBuf bytes.Buffer
	ctx := cmdio.InContext(t.Context(), cmdio.NewTestIOWith(nil, &outBuf, &errBuf, cmdio.TestOptions{}))
	ctx = cmdctx.SetWorkspaceClient(ctx, newTestWorkspaceClient(t, srv.URL))
	cmd.SetContext(ctx)
	cmd.SetOut(&outBuf)
	require.NoError(t, cmd.RunE(cmd, nil))
	return outBuf.String(), errBuf.String()
}

func TestRunPrintsRecapHint(t *testing.T) {
	inWindow := time.Date(2026, 12, 15, 9, 0, 0, 0, time.Local)
	afterWindow := time.Date(2027, 2, 1, 9, 0, 0, 0, time.Local)

	tests := []struct {
		name     string
		output   flags.Output
		now      time.Time
		wantHint bool
	}{
		{
			name:     "text in window",
			output:   flags.OutputText,
			now:      inWindow,
			wantHint: true,
		},
		{
			name:   "text after window",
			output: flags.OutputText,
			now:    afterWindow,
		},
		{
			name:   "json in window",
			output: flags.OutputJSON,
			now:    inWindow,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			pinRunClock(t, tc.now)
			stdout, stderr := runSubmitSplitStreams(t, tc.output)

			assert.NotContains(t, stdout, expectedRecapHint, "the hint must never reach stdout")
			if tc.wantHint {
				assert.Contains(t, stderr, expectedRecapHint)
			} else {
				assert.NotContains(t, stderr, expectedRecapHint)
			}
		})
	}
}

func TestRunDryRunWithFilePassesPreRun(t *testing.T) {
	cmd := newRunCommand(true)
	require.NoError(t, cmd.Flags().Set("file", "run.yaml"))
	require.NoError(t, cmd.Flags().Set("dry-run", "true"))
	assert.NoError(t, cmd.PreRunE(cmd, nil))
}

func TestWorkloadFlagsExistOnRun(t *testing.T) {
	cmd := newRunCommand(true)
	for _, name := range []string{"file", "watch", "override", "dry-run", "idempotency-key"} {
		assert.NotNil(t, cmd.Flags().Lookup(name), name)
	}
}

func TestRecapAndRunFlagSeparation(t *testing.T) {
	tests := []struct {
		name   string
		cmd    *cobra.Command
		args   []string
		errMsg string
	}{
		{
			name:   "recap with file",
			cmd:    newRecap2026Command(),
			args:   []string{"-f", "run.yaml"},
			errMsg: "unknown shorthand flag: 'f'",
		},
		{
			name:   "recap with watch and dry-run",
			cmd:    newRecap2026Command(),
			args:   []string{"--watch", "--dry-run"},
			errMsg: "unknown flag: --watch",
		},
		{
			name:   "recap with override",
			cmd:    newRecap2026Command(),
			args:   []string{"--override", "compute.num_accelerators=8"},
			errMsg: "unknown flag: --override",
		},
		{
			name:   "recap with idempotency key",
			cmd:    newRecap2026Command(),
			args:   []string{"--idempotency-key", "k"},
			errMsg: "unknown flag: --idempotency-key",
		},
		{
			name:   "stats file on run",
			cmd:    newRunCommand(true),
			args:   []string{"--recap-stats-file", "stats.json"},
			errMsg: "unknown flag: --recap-stats-file",
		},
		{
			name:   "open on run",
			cmd:    newRunCommand(true),
			args:   []string{"--open"},
			errMsg: "unknown flag: --open",
		},
		{
			name:   "explicit false open on run",
			cmd:    newRunCommand(true),
			args:   []string{"--open=false"},
			errMsg: "unknown flag: --open",
		},
		{
			name:   "recap command as flag on run",
			cmd:    newRunCommand(true),
			args:   []string{"--recap2026"},
			errMsg: "unknown flag: --recap2026",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.ErrorContains(t, tc.cmd.Flags().Parse(tc.args), tc.errMsg)
		})
	}
}

func TestRunDryRunRequiresFile(t *testing.T) {
	cmd := newRunCommand(true)
	cmd.SetContext(cmdio.MockDiscard(t.Context()))
	cmd.SetArgs([]string{"--dry-run"})
	assert.ErrorContains(t, cmd.Execute(), `required flag(s) "file" not set`)
}

// An --idempotency-key over 64 characters is a usage error, in text and JSON mode alike.
func TestRunIdempotencyKeyTooLongIsUsageError(t *testing.T) {
	srv := dryRunServer(t, validateConfigResponse{}, nil)
	for _, out := range []flags.Output{flags.OutputText, flags.OutputJSON} {
		result := runDryRunCmd(t, dryRunValidationTimeout, out, srv.URL, minimalConfig, "--dry-run", "--idempotency-key", strings.Repeat("x", 65))
		require.Error(t, result.err, out)
		assert.Equal(t, exitcode.Usage, root.ExitStatus(result.err), out)
	}
}
