package aircmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/aitools/mcpconfig"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/exitcode"
	"github.com/databricks/cli/libs/filer"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/ssh/keys"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMakeInteractive(t *testing.T) {
	cfg := &runConfig{EnvVariables: map[string]string{"FOO": "bar"}}

	require.NoError(t, makeInteractive(cfg, "air-ssh-0123456789abcdef", "0.290.0", 90*time.Second, time.Hour))

	assert.Equal(t, map[string]string{
		"FOO":                            "bar",
		"DATABRICKS_AIR_SSH_SESSION_ID":  "air-ssh-0123456789abcdef",
		"DATABRICKS_AIR_SSH_CLI_VERSION": "0.290.0",
		// The launcher refuses a multi-node session without it.
		"DATABRICKS_AIR_SSH_MULTI_NODE": "1",
	}, cfg.EnvVariables)
	// An interactive session is never retried.
	assert.Equal(t, 0, *cfg.MaxRetries)
	require.NotNil(t, cfg.Command)
	assert.Equal(t, sshSetupCommand, *cfg.Command)
	// Rounded up to whole minutes.
	assert.Equal(t, map[string]any{"time_limit_minutes": int64(2)}, cfg.interactive.body())
}

// With no --time-limit, the server shuts down, which ends the run, after ssh connect's idle delay.
func TestMakeInteractiveLeavesDefaultTimeLimitToServer(t *testing.T) {
	cfg := &runConfig{}

	require.NoError(t, makeInteractive(cfg, "air-ssh-0123456789abcdef", "0.290.0", 0, time.Hour))

	assert.Equal(t, map[string]any{}, cfg.interactive.body())
	assert.Equal(t, "600", cfg.EnvVariables["DATABRICKS_AIR_SSH_SHUTDOWN_DELAY_SECONDS"])
}

func TestMakeInteractiveRejects(t *testing.T) {
	for _, tc := range []struct {
		name    string
		cfg     runConfig
		limit   time.Duration
		wantErr string
	}{
		{
			name:    "negative limit",
			limit:   -time.Minute,
			wantErr: "--time-limit cannot be negative",
		},
		{
			name:    "session in env",
			cfg:     runConfig{EnvVariables: map[string]string{"DATABRICKS_AIR_SSH_SESSION_ID": "x"}},
			wantErr: "env_variables cannot set DATABRICKS_AIR_SSH_SESSION_ID",
		},
		{
			name:    "version in secrets",
			cfg:     runConfig{Secrets: map[string]string{"DATABRICKS_AIR_SSH_CLI_VERSION": "s/k"}},
			wantErr: "secrets cannot set DATABRICKS_AIR_SSH_CLI_VERSION",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.ErrorContains(t, makeInteractive(&tc.cfg, "air-ssh-0123456789abcdef", "0.290.0", tc.limit, time.Hour), tc.wantErr)
		})
	}
}

func TestNewSSHSessionName(t *testing.T) {
	a, err := newSSHSessionName()
	require.NoError(t, err)
	b, err := newSSHSessionName()
	require.NoError(t, err)

	// The shape the in-job launcher accepts.
	assert.Regexp(t, `^[A-Za-z0-9_-]{1,64}$`, a)
	assert.NotEqual(t, a, b)
	// Every generated name passes the check that guards the run's env vars.
	assert.True(t, validSSHSessionName(a))
	assert.True(t, validSSHSessionName(b))
}

func TestCheckSSHRunEnv(t *testing.T) {
	const good = "air-ssh-0123456789abcdef"
	tests := []struct {
		name    string
		session string
		version string
		wantErr string
	}{
		{
			name:    "good pair",
			session: good,
			version: "0.250.0",
		},
		{
			name:    "dev version",
			session: good,
			version: "1.31.0-dev+abc123",
		},
		{
			name:    "path in session",
			session: "../x",
			version: "0.250.0",
			wantErr: `invalid session "../x"`,
		},
		{
			name:    "upper-case hex",
			session: "air-ssh-0123456789ABCDEF",
			version: "0.250.0",
			wantErr: "invalid session",
		},
		{
			name:    "short hex",
			session: "air-ssh-0123456789abcde",
			version: "0.250.0",
			wantErr: "invalid session",
		},
		{
			name:    "no prefix",
			session: "0123456789abcdef",
			version: "0.250.0",
			wantErr: "invalid session",
		},
		{
			name:    "path in version",
			session: good,
			version: "../0.250.0",
			wantErr: `invalid CLI version "../0.250.0"`,
		},
		{
			name:    "not a version",
			session: good,
			version: "latest",
			wantErr: "invalid CLI version",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := checkSSHRunEnv(42, tt.session, tt.version)
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tt.wantErr)
			assert.ErrorContains(t, err, "run 42 ")
		})
	}
}

func TestRunEndedError(t *testing.T) {
	running := &jobs.Run{RunId: 7, State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateRunning}}
	assert.NoError(t, runEndedError(running))
	assert.NoError(t, runEndedError(&jobs.Run{RunId: 7}))

	failed := &jobs.Run{RunId: 7, State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateInternalError, StateMessage: "no capacity"}}
	assert.EqualError(t, runEndedError(failed), "run 7 ended (INTERNAL_ERROR): no capacity")

	// The result state says how it ended, and an empty message leaves no trailing colon.
	canceled := &jobs.Run{RunId: 7, State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateTerminated, ResultState: jobs.RunResultStateCanceled}}
	assert.EqualError(t, runEndedError(canceled), "run 7 ended (CANCELED)")

	// The backend's termination message wins over the state message and is printed as is.
	noSshd := &jobs.Run{
		RunId:  7,
		State:  &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateTerminated, ResultState: jobs.RunResultStateFailed, StateMessage: "Task failed"},
		Status: &jobs.RunStatus{TerminationDetails: &jobs.TerminationDetails{Message: "USER_ERROR SSH_SERVER_START_FAILED: the image has no runnable /usr/sbin/sshd"}},
	}
	assert.EqualError(t, runEndedError(noSshd), "run 7 ended (FAILED): USER_ERROR SSH_SERVER_START_FAILED: the image has no runnable /usr/sbin/sshd")
}

func TestSubmitRunSendsInteractive(t *testing.T) {
	server := testserver.New(t)
	t.Cleanup(server.Close)
	server.Handle("POST", "/api/2.2/jobs/runs/submit", func(req testserver.Request) any {
		var body map[string]any
		require.NoError(t, json.Unmarshal(req.Body, &body))
		airTask := body["tasks"].([]any)[0].(map[string]any)["ai_runtime_task"].(map[string]any)
		assert.Equal(t, map[string]any{"time_limit_minutes": float64(120)}, airTask["interactive"])
		// The no-op setup command.sh is the run's command, so its path is sent.
		deployment := airTask["deployments"].([]any)[0].(map[string]any)
		assert.Equal(t, "/command.sh", deployment["command_path"])
		return jobs.SubmitRunResponse{RunId: 42}
	})
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token", WorkspaceID: "123"})
	require.NoError(t, err)
	payload := buildSubmitPayload(&runConfig{
		ExperimentName: "exp",
		Command:        new(sshSetupCommand),
		Compute:        &computeConfig{AcceleratorType: "GPU_1xH100", NumAccelerators: 1},
	}, "/command.sh", "4", "", snapshotResult{}, nil)

	runID, err := submitRun(t.Context(), w, payload, "", "", "", nil, &interactiveSettings{timeLimitMinutes: 120})

	require.NoError(t, err)
	assert.Equal(t, int64(42), runID)
}

func TestCancelSessionRun(t *testing.T) {
	server := testserver.New(t)
	t.Cleanup(server.Close)
	var canceled int64
	server.Handle("POST", "/api/2.2/jobs/runs/cancel", func(req testserver.Request) any {
		var body jobs.CancelRun
		require.NoError(t, json.Unmarshal(req.Body, &body))
		canceled = body.RunId
		return map[string]any{}
	})
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
	require.NoError(t, err)
	// It usually follows a Ctrl-C, so a canceled context must not stop the cancel.
	ctx, cancel := context.WithCancel(cmdio.MockDiscard(t.Context()))
	cancel()

	cancelSessionRun(ctx, w, 42, "which no session connected to", false)

	assert.Equal(t, int64(42), canceled)
}

func TestRunStaysUpHint(t *testing.T) {
	assert.Equal(t, "The run stays up until its time limit.", runStaysUpHint(true))
	assert.Equal(t, "The run ends once no client has been connected for 10 minutes, or at its time limit.", runStaysUpHint(false))
}

func TestAirCancelCommand(t *testing.T) {
	// The hint must reach the workspace the run was submitted to.
	assert.Equal(t, "databricks air cancel 42 -p staging", airCancelCommand("staging", "42"))
	assert.Equal(t, "databricks air cancel 42", airCancelCommand("", "42"))
	assert.Equal(t, "databricks air cancel 42 -p 'my profile'", airCancelCommand("my profile", "42"))
}

func TestCLIInvocationSpellsTheCLIAsInvoked(t *testing.T) {
	for _, tc := range []struct {
		name     string
		goos     string
		arg0     string
		want     string
		runnable bool
	}{
		// Found on PATH: the bare name works from anywhere.
		{
			name:     "bare name",
			goos:     "linux",
			arg0:     "databricks",
			want:     "databricks",
			runnable: true,
		},
		{
			name:     "empty",
			goos:     "linux",
			want:     "databricks",
			runnable: true,
		},
		// Run by path, as a dev build is: the same path runs the same build.
		{
			name:     "relative path",
			goos:     "linux",
			arg0:     "./databricks",
			want:     "./databricks",
			runnable: true,
		},
		{
			name:     "path with a space",
			goos:     "darwin",
			arg0:     "/opt/my cli/databricks",
			want:     "'/opt/my cli/databricks'",
			runnable: true,
		},
		// cmd.exe and PowerShell both run a backslash path as typed, but neither runs a
		// single-quoted one.
		{
			name:     "windows relative path",
			goos:     "windows",
			arg0:     `.\databricks.exe`,
			want:     `.\databricks.exe`,
			runnable: true,
		},
		{
			name:     "windows absolute path",
			goos:     "windows",
			arg0:     `C:\tools\databricks.exe`,
			want:     `C:\tools\databricks.exe`,
			runnable: true,
		},
		{
			name:     "windows bare name",
			goos:     "windows",
			arg0:     "databricks.exe",
			want:     "databricks",
			runnable: true,
		},
		// PowerShell needs `&` before a quoted program name, which breaks cmd.exe.
		{
			name: "windows path with a space",
			goos: "windows",
			arg0: `C:\Program Files\databricks.exe`,
			want: `C:\Program Files\databricks.exe`,
		},
		// No quoting keeps a % literal in cmd.exe.
		{
			name: "windows path no quoting keeps literal",
			goos: "windows",
			arg0: `C:\100%\databricks.exe`,
			want: `C:\100%\databricks.exe`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, runnable := cliInvocationFor(tc.goos, tc.arg0)
			assert.Equal(t, tc.want, got)
			assert.Equal(t, tc.runnable, runnable)
		})
	}
}

func TestSpellCLINamesThePATHBinaryDatabricks(t *testing.T) {
	dir := t.TempDir()
	onPath := filepath.Join(dir, "databricks")
	other := filepath.Join(dir, "dev-databricks")
	require.NoError(t, os.WriteFile(onPath, nil, 0o755))
	require.NoError(t, os.WriteFile(other, nil, 0o755))
	lookPath := func(string) (string, error) { return onPath, nil }

	// A shell that passes the PATH binary's full path still gets the short name.
	assert.Equal(t, "databricks", spellCLI(runtime.GOOS, onPath, lookPath))

	// Any other binary keeps its path, spelled as cliInvocationFor spells it on this platform,
	// since `databricks` would run a different build.
	want, _ := cliInvocationFor(runtime.GOOS, other)
	require.NotEqual(t, "databricks", want)
	assert.Equal(t, want, spellCLI(runtime.GOOS, other, lookPath))
	assert.Equal(t, want, spellCLI(runtime.GOOS, other, func(string) (string, error) { return "", exec.ErrNotFound }))
}

func TestAirHintCLIKeepsOnlyARelativePath(t *testing.T) {
	for _, tc := range []struct {
		name string
		goos string
		arg0 string
		want string
	}{
		{
			name: "dev build",
			goos: "linux",
			arg0: "./databricks",
			want: "./databricks",
		},
		{
			name: "parent directory",
			goos: "darwin",
			arg0: "../cli/databricks",
			want: "../cli/databricks",
		},
		{
			name: "subdirectory",
			goos: "linux",
			arg0: "bin/databricks",
			want: "bin/databricks",
		},
		{
			name: "windows subdirectory",
			goos: "windows",
			arg0: `bin\databricks.exe`,
			want: `bin\databricks.exe`,
		},
		{
			name: "windows rooted path",
			goos: "windows",
			arg0: `\tools\databricks.exe`,
			want: "databricks",
		},
		{
			name: "windows dev build",
			goos: "windows",
			arg0: `.\databricks.exe`,
			want: `.\databricks.exe`,
		},
		// A shim execs the real binary by its versioned install path, which the next upgrade
		// removes.
		{
			name: "version-manager shim",
			goos: "linux",
			arg0: "/home/me/.local/share/mise/installs/databricks/0.250.0/databricks",
			want: "databricks",
		},
		{
			name: "windows full path from PowerShell",
			goos: "windows",
			arg0: `C:\Users\me\AppData\Local\Microsoft\WinGet\Links\databricks.exe`,
			want: "databricks",
		},
		{
			name: "bare name",
			goos: "linux",
			arg0: "databricks",
			want: "databricks",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, airHintCLIFor(tc.goos, tc.arg0))
		})
	}
}

func TestAirSSHHintsNameTheInvokedCLI(t *testing.T) {
	saved := cliArg0
	t.Cleanup(func() { cliArg0 = saved })
	cliArg0 = "./databricks"
	assert.Equal(t, "./databricks air ssh --run 42 -p dev", airSSHCommand("dev", "--run", "42"))
	// Other air hints name the released CLI.
	assert.Equal(t, "databricks air get 42 -p dev", airRunCommand("dev", "get", "42"))

	// No quoting keeps a control character literal, so the hint falls back to the bare name.
	cliArg0 = "./a\tb/databricks"
	assert.Equal(t, "databricks air ssh --run 42 -p dev", airSSHCommand("dev", "--run", "42"))
}

func TestCLIInvocationMakesARelativePathAbsoluteWhenTheStepsLeaveTheCwd(t *testing.T) {
	saved := cliArg0
	t.Cleanup(func() { cliArg0 = saved })
	cliArg0 = filepath.Join(".", "bin", "databricks")
	abs, err := mcpconfig.AbsoluteAsWritten(cliArg0)
	require.NoError(t, err)
	require.True(t, filepath.IsAbs(abs))
	assert.Equal(t, spellCLI(runtime.GOOS, abs, exec.LookPath), cliInvocation(true))
	assert.Equal(t, spellCLI(runtime.GOOS, cliArg0, exec.LookPath), cliInvocation(false))
}

func TestConvertNextStepsCdOnlyWhenLeavingTheCwdAndQuoteTheDir(t *testing.T) {
	assert.Equal(t, []string{
		"./databricks bundle validate",
		"./databricks bundle deploy",
		"./databricks bundle run job --no-wait",
	}, convertNextSteps("linux", ".", "./databricks", "job"))

	assert.Equal(t, []string{
		"cd 'my out'",
		"/src/cli/databricks bundle validate",
		"/src/cli/databricks bundle deploy",
		"/src/cli/databricks bundle run job --no-wait",
	}, convertNextSteps("linux", "my out", "/src/cli/databricks", "job"))

	assert.Equal(t, "cd sub", convertNextSteps("linux", "sub", "databricks", "job")[0])
}

func TestMakeInteractiveRejectsNonPositiveStartupTimeout(t *testing.T) {
	assert.ErrorContains(t, makeInteractive(&runConfig{}, "air-ssh-0123456789abcdef", "0.290.0", 0, 0), "--startup-timeout must be positive, got 0s")
}

func TestRunAliveCheckEndsTheWaitOnAnErrorThatWontFixItself(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		code   string
	}{
		{
			name:   "permission denied",
			status: 403,
			code:   "PERMISSION_DENIED",
		},
		{
			name:   "run gone",
			status: 404,
			code:   "RESOURCE_DOES_NOT_EXIST",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := testserver.New(t)
			t.Cleanup(server.Close)
			server.Handle("GET", "/api/2.2/jobs/runs/get", func(testserver.Request) any {
				return testserver.Response{StatusCode: tc.status, Body: map[string]string{"error_code": tc.code, "message": "no"}}
			})
			w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token", WorkspaceID: "123"})
			require.NoError(t, err)

			_, err = runAliveCheck(w, 42, false)(t.Context())
			assert.ErrorContains(t, err, "cannot read run 42")
		})
	}
}

func TestRunAliveCheckKeepsWaitingOnAnErrorThatMayPass(t *testing.T) {
	// A failed status read during a long wait for compute says nothing about the run.
	server := testserver.New(t)
	t.Cleanup(server.Close)
	server.Handle("GET", "/api/2.2/jobs/runs/get", func(testserver.Request) any {
		return testserver.Response{StatusCode: 500, Body: map[string]string{"error_code": "INTERNAL_ERROR", "message": "try again"}}
	})
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token", WorkspaceID: "123"})
	require.NoError(t, err)

	status, err := runAliveCheck(w, 42, false)(t.Context())
	assert.NoError(t, err)
	// Nothing says the run is running yet, so the wait isn't put on the SSH server.
	assert.Equal(t, waitingForWorkloadStatus, status)
}

func TestRunAliveCheckEndsTheWaitWithTheBackendMessageWhenTheRunEnds(t *testing.T) {
	// A run that ends before a session connects fails the wait with the backend's termination
	// message. The client wraps that error as not connected, since no session started.
	server := testserver.New(t)
	t.Cleanup(server.Close)
	server.Handle("GET", "/api/2.2/jobs/runs/get", func(testserver.Request) any {
		return jobs.Run{
			RunId:  42,
			State:  &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateTerminated, ResultState: jobs.RunResultStateFailed, StateMessage: "Task failed"},
			Status: &jobs.RunStatus{TerminationDetails: &jobs.TerminationDetails{Message: "USER_ERROR SSH_SERVER_START_FAILED: the image has no runnable /usr/sbin/sshd"}},
		}
	})
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token", WorkspaceID: "123"})
	require.NoError(t, err)

	_, err = runAliveCheck(w, 42, false)(t.Context())
	assert.EqualError(t, err, "run 42 ended (FAILED): USER_ERROR SSH_SERVER_START_FAILED: the image has no runnable /usr/sbin/sshd")
}

func TestRunAliveCheckKeepsItsStatusWhenAReadFails(t *testing.T) {
	// A failed read says nothing about whether the run started, so the spinner keeps the status
	// it last had, here AIR's own capacity message.
	server := testserver.New(t)
	t.Cleanup(server.Close)
	reads := 0
	server.Handle("GET", "/api/2.2/jobs/runs/get", func(testserver.Request) any {
		reads++
		if reads == 2 {
			return testserver.Response{StatusCode: 500, Body: map[string]string{"error_code": "INTERNAL_ERROR", "message": "try again"}}
		}
		return jobs.Run{RunId: 42, State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStatePending}, Tasks: []jobs.RunTask{{RunId: 43}}}
	})
	server.Handle("GET", "/api/2.2/jobs/runs/get-output", func(testserver.Request) any {
		return map[string]any{"ai_runtime_task_output": map[string]string{"status_message": "STATUS: Waiting for GPU compute capacity to become available."}}
	})
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token", WorkspaceID: "123"})
	require.NoError(t, err)
	check := runAliveCheck(w, 42, false)

	first, err := check(t.Context())
	require.NoError(t, err)
	second, err := check(t.Context())
	require.NoError(t, err)

	assert.Equal(t, waitingForComputeStatus, first)
	assert.Equal(t, waitingForComputeStatus, second)
}

func TestRunAliveCheckRefreshesAIRsStatusEveryFewPolls(t *testing.T) {
	server := testserver.New(t)
	t.Cleanup(server.Close)
	server.Handle("GET", "/api/2.2/jobs/runs/get", func(testserver.Request) any {
		return jobs.Run{RunId: 42, State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStatePending}, Tasks: []jobs.RunTask{{RunId: 43}}}
	})
	outputs := 0
	server.Handle("GET", "/api/2.2/jobs/runs/get-output", func(testserver.Request) any {
		outputs++
		return map[string]any{"ai_runtime_task_output": map[string]string{"status_message": "STATUS: Waiting for GPU compute capacity to become available."}}
	})
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token", WorkspaceID: "123"})
	require.NoError(t, err)
	check := runAliveCheck(w, 42, false)

	for range statusMessageRefreshEveryNPolls + 1 {
		status, err := check(t.Context())
		require.NoError(t, err)
		assert.Equal(t, waitingForComputeStatus, status)
	}

	assert.Equal(t, 2, outputs)
}

func TestRunAliveCheckKeepsAIRsStatusWhenItsReadFails(t *testing.T) {
	server := testserver.New(t)
	t.Cleanup(server.Close)
	server.Handle("GET", "/api/2.2/jobs/runs/get", func(testserver.Request) any {
		return jobs.Run{RunId: 42, State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStatePending}, Tasks: []jobs.RunTask{{RunId: 43}}}
	})
	outputs := 0
	server.Handle("GET", "/api/2.2/jobs/runs/get-output", func(testserver.Request) any {
		outputs++
		if outputs > 1 {
			return testserver.Response{StatusCode: 500, Body: map[string]string{"error_code": "INTERNAL_ERROR", "message": "try again"}}
		}
		return map[string]any{"ai_runtime_task_output": map[string]string{"status_message": "STATUS: Waiting for GPU compute capacity to become available."}}
	})
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token", WorkspaceID: "123"})
	require.NoError(t, err)
	check := runAliveCheck(w, 42, false)

	// The second read, on the first refresh poll, fails.
	for range statusMessageRefreshEveryNPolls + 1 {
		status, err := check(t.Context())
		require.NoError(t, err)
		assert.Equal(t, waitingForComputeStatus, status)
	}
	assert.Equal(t, 2, outputs)
}

func TestRunAliveCheckReadsAIRsStatusAfreshForALaterWait(t *testing.T) {
	// A run that goes back to waiting after it ran reads AIR's status afresh, not the earlier one.
	server := testserver.New(t)
	t.Cleanup(server.Close)
	states := []jobs.RunLifeCycleState{jobs.RunLifeCycleStatePending, jobs.RunLifeCycleStateRunning, jobs.RunLifeCycleStatePending}
	messages := []string{"STATUS: Waiting for GPU compute capacity to become available.", "", ""}
	server.Handle("GET", "/api/2.2/jobs/runs/get", func(testserver.Request) any {
		state := states[0]
		states = states[1:]
		return jobs.Run{RunId: 42, State: &jobs.RunState{LifeCycleState: state}, Tasks: []jobs.RunTask{{RunId: 43, State: &jobs.RunState{LifeCycleState: state}}}}
	})
	server.Handle("GET", "/api/2.2/jobs/runs/get-output", func(testserver.Request) any {
		message := messages[0]
		messages = messages[1:]
		return map[string]any{"ai_runtime_task_output": map[string]string{"status_message": message}}
	})
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token", WorkspaceID: "123"})
	require.NoError(t, err)
	check := runAliveCheck(w, 42, false)

	var got []string
	for range 3 {
		status, err := check(t.Context())
		require.NoError(t, err)
		got = append(got, status)
	}

	assert.Equal(t, []string{waitingForComputeStatus, "", waitingForWorkloadStatus}, got)
}

func TestRunAliveCheckReadsARequeuedAttemptsStatusAtOnce(t *testing.T) {
	// A preempted attempt's requeued task run appears while the run stays pending, with no
	// running poll between.
	server := testserver.New(t)
	t.Cleanup(server.Close)
	polls := 0
	server.Handle("GET", "/api/2.2/jobs/runs/get", func(testserver.Request) any {
		polls++
		tasks := []jobs.RunTask{{RunId: 43, State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStatePending}}}
		if polls > 1 {
			tasks = []jobs.RunTask{
				{RunId: 43, State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateTerminated}},
				{RunId: 44, AttemptNumber: 1, State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStatePending}},
			}
		}
		return jobs.Run{RunId: 42, State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStatePending}, Tasks: tasks}
	})
	server.Handle("GET", "/api/2.2/jobs/runs/get-output", func(r testserver.Request) any {
		message := ""
		if r.URL.Query().Get("run_id") == "44" {
			message = "STATUS: Waiting for GPU compute capacity to become available."
		}
		return map[string]any{"ai_runtime_task_output": map[string]string{"status_message": message}}
	})
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token", WorkspaceID: "123"})
	require.NoError(t, err)
	check := runAliveCheck(w, 42, false)

	first, err := check(t.Context())
	require.NoError(t, err)
	second, err := check(t.Context())
	require.NoError(t, err)

	assert.Equal(t, waitingForWorkloadStatus, first)
	assert.Equal(t, waitingForComputeStatus, second)
}

func TestRunAliveCheckFollowsARequeuedAttemptUnderARunningRun(t *testing.T) {
	// The preempted attempt ended and its requeued task run waits for compute.
	server := testserver.New(t)
	t.Cleanup(server.Close)
	server.Handle("GET", "/api/2.2/jobs/runs/get", func(testserver.Request) any {
		return jobs.Run{RunId: 42, State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateRunning}, Tasks: []jobs.RunTask{
			{RunId: 43, State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateTerminated}},
			{RunId: 44, AttemptNumber: 1, State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStatePending}},
		}}
	})
	server.Handle("GET", "/api/2.2/jobs/runs/get-output", func(testserver.Request) any {
		return map[string]any{"ai_runtime_task_output": map[string]string{"status_message": "STATUS: Waiting for GPU compute capacity to become available."}}
	})
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token", WorkspaceID: "123"})
	require.NoError(t, err)

	status, err := runAliveCheck(w, 42, false)(t.Context())

	require.NoError(t, err)
	assert.Equal(t, waitingForComputeStatus, status)
}

func TestRunAliveCheckOfARunningRunShowsNothingWhenAReadFails(t *testing.T) {
	// A reconnect knows its run is running: a failed first read must not say it waits.
	server := testserver.New(t)
	t.Cleanup(server.Close)
	server.Handle("GET", "/api/2.2/jobs/runs/get", func(testserver.Request) any {
		return testserver.Response{StatusCode: 500, Body: map[string]string{"error_code": "INTERNAL_ERROR", "message": "try again"}}
	})
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token", WorkspaceID: "123"})
	require.NoError(t, err)

	status, err := runAliveCheck(w, 42, true)(t.Context())

	require.NoError(t, err)
	assert.Empty(t, status)
}

func TestRunAliveCheckOfAReconnectReadsNoStatusOnItsFirstPoll(t *testing.T) {
	server := testserver.New(t)
	t.Cleanup(server.Close)
	server.Handle("GET", "/api/2.2/jobs/runs/get", func(testserver.Request) any {
		return jobs.Run{RunId: 42, State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateRunning}, Tasks: []jobs.RunTask{{RunId: 43, State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateRunning}}}}
	})
	outputs := 0
	server.Handle("GET", "/api/2.2/jobs/runs/get-output", func(testserver.Request) any {
		outputs++
		return map[string]any{"ai_runtime_task_output": map[string]string{}}
	})
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token", WorkspaceID: "123"})
	require.NoError(t, err)

	check := runAliveCheck(w, 42, true)

	status, err := check(t.Context())
	require.NoError(t, err)
	assert.Empty(t, status)
	// Its server is normally up, so the first fetch shouldn't wait on a status read.
	assert.Zero(t, outputs)

	// A second poll means the server wasn't up: AIR may still be waiting for capacity.
	_, err = check(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 1, outputs)
}

func TestRunAliveCheckRereadsACapacityMessageUnderAStartedRunEverySecondPoll(t *testing.T) {
	// The Jobs run reads RUNNING throughout, so only AIR clearing its message shows the GPU came.
	server := testserver.New(t)
	t.Cleanup(server.Close)
	server.Handle("GET", "/api/2.2/jobs/runs/get", func(testserver.Request) any {
		return jobs.Run{RunId: 42, State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateRunning}, Tasks: []jobs.RunTask{{RunId: 43, State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateRunning}}}}
	})
	messages := []string{"STATUS: Waiting for GPU compute capacity to become available.", ""}
	reads := 0
	server.Handle("GET", "/api/2.2/jobs/runs/get-output", func(testserver.Request) any {
		reads++
		message := messages[0]
		messages = messages[1:]
		return map[string]any{"ai_runtime_task_output": map[string]string{"status_message": message}}
	})
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token", WorkspaceID: "123"})
	require.NoError(t, err)
	check := runAliveCheck(w, 42, false)

	first, err := check(t.Context())
	require.NoError(t, err)
	second, err := check(t.Context())
	require.NoError(t, err)
	third, err := check(t.Context())
	require.NoError(t, err)

	assert.Equal(t, waitingForComputeStatus, first)
	// The second poll keeps the message without a read; the third reads that AIR cleared it.
	assert.Equal(t, waitingForComputeStatus, second)
	assert.Empty(t, third)
	assert.Equal(t, 2, reads)
}

func TestRunAliveCheckDropsTheOldMessageWhenATransitionReadFails(t *testing.T) {
	// A run that starts belongs to a new status; a failed read must not keep the capacity text.
	server := testserver.New(t)
	t.Cleanup(server.Close)
	polls := 0
	server.Handle("GET", "/api/2.2/jobs/runs/get", func(testserver.Request) any {
		polls++
		state := jobs.RunLifeCycleStatePending
		if polls > 1 {
			state = jobs.RunLifeCycleStateRunning
		}
		return jobs.Run{RunId: 42, State: &jobs.RunState{LifeCycleState: state}, Tasks: []jobs.RunTask{{RunId: 43, State: &jobs.RunState{LifeCycleState: state}}}}
	})
	outputs := 0
	server.Handle("GET", "/api/2.2/jobs/runs/get-output", func(testserver.Request) any {
		outputs++
		if outputs > 1 {
			return testserver.Response{StatusCode: 500, Body: map[string]string{"error_code": "INTERNAL_ERROR", "message": "try again"}}
		}
		return map[string]any{"ai_runtime_task_output": map[string]string{"status_message": "STATUS: Waiting for GPU compute capacity to become available."}}
	})
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token", WorkspaceID: "123"})
	require.NoError(t, err)
	check := runAliveCheck(w, 42, false)

	first, err := check(t.Context())
	require.NoError(t, err)
	second, err := check(t.Context())
	require.NoError(t, err)

	assert.Equal(t, waitingForComputeStatus, first)
	assert.Empty(t, second)
}

func TestRunAliveCheckRetriesAFailedTransitionReadOnTheNextPoll(t *testing.T) {
	// The run starts while AIR still waits for capacity; the read at the start fails once.
	server := testserver.New(t)
	t.Cleanup(server.Close)
	polls := 0
	server.Handle("GET", "/api/2.2/jobs/runs/get", func(testserver.Request) any {
		polls++
		state := jobs.RunLifeCycleStatePending
		if polls > 1 {
			state = jobs.RunLifeCycleStateRunning
		}
		return jobs.Run{RunId: 42, State: &jobs.RunState{LifeCycleState: state}, Tasks: []jobs.RunTask{{RunId: 43, State: &jobs.RunState{LifeCycleState: state}}}}
	})
	outputs := 0
	server.Handle("GET", "/api/2.2/jobs/runs/get-output", func(testserver.Request) any {
		outputs++
		if outputs == 2 {
			return testserver.Response{StatusCode: 500, Body: map[string]string{"error_code": "INTERNAL_ERROR", "message": "try again"}}
		}
		return map[string]any{"ai_runtime_task_output": map[string]string{"status_message": "STATUS: Waiting for GPU compute capacity to become available."}}
	})
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token", WorkspaceID: "123"})
	require.NoError(t, err)
	check := runAliveCheck(w, 42, false)

	var got []string
	for range 3 {
		status, err := check(t.Context())
		require.NoError(t, err)
		got = append(got, status)
	}

	assert.Equal(t, []string{waitingForComputeStatus, "", waitingForComputeStatus}, got)
	assert.Equal(t, 3, outputs)
}

func TestRunAliveCheckRetriesTheReadOfAChangeThatCameDuringARetry(t *testing.T) {
	// The first read fails; the run starts on the next poll and that read fails too. The start
	// gets its own retry.
	server := testserver.New(t)
	t.Cleanup(server.Close)
	polls := 0
	server.Handle("GET", "/api/2.2/jobs/runs/get", func(testserver.Request) any {
		polls++
		state := jobs.RunLifeCycleStatePending
		if polls > 1 {
			state = jobs.RunLifeCycleStateRunning
		}
		return jobs.Run{RunId: 42, State: &jobs.RunState{LifeCycleState: state}, Tasks: []jobs.RunTask{{RunId: 43, State: &jobs.RunState{LifeCycleState: state}}}}
	})
	outputs := 0
	server.Handle("GET", "/api/2.2/jobs/runs/get-output", func(testserver.Request) any {
		outputs++
		if outputs <= 2 {
			return testserver.Response{StatusCode: 500, Body: map[string]string{"error_code": "INTERNAL_ERROR", "message": "try again"}}
		}
		return map[string]any{"ai_runtime_task_output": map[string]string{"status_message": "STATUS: Waiting for GPU compute capacity to become available."}}
	})
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token", WorkspaceID: "123"})
	require.NoError(t, err)
	check := runAliveCheck(w, 42, false)

	var got []string
	for range 3 {
		status, err := check(t.Context())
		require.NoError(t, err)
		got = append(got, status)
	}

	assert.Equal(t, []string{waitingForWorkloadStatus, "", waitingForComputeStatus}, got)
	assert.Equal(t, 3, outputs)
}

func TestRunAliveCheckRetriesAFailedTransitionReadOnlyOnce(t *testing.T) {
	server := testserver.New(t)
	t.Cleanup(server.Close)
	server.Handle("GET", "/api/2.2/jobs/runs/get", func(testserver.Request) any {
		return jobs.Run{RunId: 42, State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStatePending}, Tasks: []jobs.RunTask{{RunId: 43}}}
	})
	outputs := 0
	server.Handle("GET", "/api/2.2/jobs/runs/get-output", func(testserver.Request) any {
		outputs++
		return testserver.Response{StatusCode: 500, Body: map[string]string{"error_code": "INTERNAL_ERROR", "message": "try again"}}
	})
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token", WorkspaceID: "123"})
	require.NoError(t, err)
	check := runAliveCheck(w, 42, false)

	// The first read and its one retry fail; the next read waits for the normal refresh.
	var reads []int
	for range statusMessageRefreshEveryNPolls + 1 {
		_, err := check(t.Context())
		require.NoError(t, err)
		reads = append(reads, outputs)
	}
	want := make([]int, statusMessageRefreshEveryNPolls+1)
	for i := range want {
		want[i] = 2
	}
	want[0], want[statusMessageRefreshEveryNPolls] = 1, 3
	assert.Equal(t, want, reads)
}

func TestRunAliveCheckShowsAIRsStatusUntilTheRunStarts(t *testing.T) {
	const capacity = "STATUS: Waiting for GPU compute capacity to become available."
	for _, tc := range []struct {
		name          string
		state         jobs.RunLifeCycleState
		tasks         []jobs.RunTask
		statusMessage string
		want          string
	}{
		{
			// AIR's own status names the wait; the CLI infers nothing from the state.
			name:          "pending with AIR's capacity status",
			state:         jobs.RunLifeCycleStatePending,
			tasks:         []jobs.RunTask{{RunId: 43, State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStatePending}}},
			statusMessage: capacity,
			want:          waitingForComputeStatus,
		},
		{
			name:          "running with its task pending",
			state:         jobs.RunLifeCycleStateRunning,
			tasks:         []jobs.RunTask{{RunId: 43, State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStatePending}}},
			statusMessage: capacity,
			want:          waitingForComputeStatus,
		},
		{
			// A waiting state alone doesn't say why, so the text stays neutral.
			name:  "task waiting to retry, no status",
			state: jobs.RunLifeCycleStateRunning,
			tasks: []jobs.RunTask{{RunId: 43, State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateWaitingForRetry}}},
			want:  waitingForWorkloadStatus,
		},
		{
			name:  "pending with no task yet",
			state: jobs.RunLifeCycleStatePending,
			want:  waitingForWorkloadStatus,
		},
		{
			// A queued run waits as much as a pending one: only a started one is the SSH phase.
			name:  "queued run",
			state: jobs.RunLifeCycleStateQueued,
			tasks: []jobs.RunTask{{RunId: 43, State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateQueued}}},
			want:  waitingForWorkloadStatus,
		},
		{
			// The Jobs run can read RUNNING before AIR has its GPU: AIR's status still wins.
			name:          "running while AIR waits for capacity",
			state:         jobs.RunLifeCycleStateRunning,
			tasks:         []jobs.RunTask{{RunId: 43, State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateRunning}}},
			statusMessage: capacity,
			want:          waitingForComputeStatus,
		},
		{
			// AIR clears its status once the workload runs: the server is starting, and the
			// client's own text applies.
			name:  "running",
			state: jobs.RunLifeCycleStateRunning,
			tasks: []jobs.RunTask{{RunId: 43, State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateRunning}}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := testserver.New(t)
			t.Cleanup(server.Close)
			server.Handle("GET", "/api/2.2/jobs/runs/get", func(testserver.Request) any {
				return jobs.Run{RunId: 42, State: &jobs.RunState{LifeCycleState: tc.state}, Tasks: tc.tasks}
			})
			server.Handle("GET", "/api/2.2/jobs/runs/get-output", func(testserver.Request) any {
				return map[string]any{"ai_runtime_task_output": map[string]string{"status_message": tc.statusMessage}}
			})
			w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token", WorkspaceID: "123"})
			require.NoError(t, err)

			status, err := runAliveCheck(w, 42, false)(t.Context())

			require.NoError(t, err)
			assert.Equal(t, tc.want, status)
		})
	}
}

func TestRunStillUp(t *testing.T) {
	for _, tc := range []struct {
		name  string
		state jobs.RunLifeCycleState
		fail  bool
		want  bool
	}{
		{
			name:  "running",
			state: jobs.RunLifeCycleStateRunning,
			want:  true,
		},
		{
			name:  "ended",
			state: jobs.RunLifeCycleStateTerminated,
		},
		// A terminating run is on its way out, so it is not up.
		{
			name:  "terminating",
			state: jobs.RunLifeCycleStateTerminating,
		},
		// A failed read doesn't say the run is up, so no hint is printed.
		{
			name: "read fails",
			fail: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := testserver.New(t)
			t.Cleanup(server.Close)
			server.Handle("GET", "/api/2.2/jobs/runs/get", func(req testserver.Request) any {
				if tc.fail {
					return testserver.Response{StatusCode: 404, Body: map[string]string{"error_code": "RESOURCE_DOES_NOT_EXIST"}}
				}
				return jobs.Run{RunId: 42, State: &jobs.RunState{LifeCycleState: tc.state}}
			})
			w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
			require.NoError(t, err)

			// A canceled context must not change the answer: the session may have ended on Ctrl-C.
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			assert.Equal(t, tc.want, runStillUp(ctx, w, 42))
		})
	}
}

// sessionCalls records what runSSHSession did to the workspace and the tunnel.
type sessionCalls struct {
	submitted, canceled, deleted, deletedLocal, recorded []string
}

// sessionFixture is a workspace whose runs/cancel and runs/get answer for run 42, and a fake
// tunnel. connectErr is what Connect returns; notConnected is what NotConnected says about it.
func sessionFixture(t *testing.T, calls *sessionCalls, connectErr error, notConnected bool) (*databricks.WorkspaceClient, SSHTunnel) {
	return sessionFixtureInState(t, calls, connectErr, notConnected, jobs.RunLifeCycleStateRunning)
}

// sessionFixtureInState is sessionFixture with run 42 in state.
func sessionFixtureInState(t *testing.T, calls *sessionCalls, connectErr error, notConnected bool, state jobs.RunLifeCycleState) (*databricks.WorkspaceClient, SSHTunnel) {
	server := testserver.New(t)
	t.Cleanup(server.Close)
	server.Handle("POST", "/api/2.2/jobs/runs/cancel", func(req testserver.Request) any {
		var body jobs.CancelRun
		require.NoError(t, json.Unmarshal(req.Body, &body))
		calls.canceled = append(calls.canceled, strconv.FormatInt(body.RunId, 10))
		return map[string]any{}
	})
	server.Handle("GET", "/api/2.2/jobs/runs/get", func(testserver.Request) any {
		return jobs.Run{RunId: 42, State: &jobs.RunState{LifeCycleState: state}}
	})
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
	require.NoError(t, err)
	return w, SSHTunnel{
		Check:      func(context.Context, *databricks.WorkspaceClient, SSHServer) error { return nil },
		Upload:     func(context.Context, *databricks.WorkspaceClient, SSHServer) error { return nil },
		CreateKeys: func(context.Context, *databricks.WorkspaceClient, SSHServer) (string, error) { return "scope-1", nil },
		Connect:    func(context.Context, *databricks.WorkspaceClient, SSHServer) error { return connectErr },
		DeleteScope: func(_ context.Context, _ *databricks.WorkspaceClient, scope string) {
			calls.deleted = append(calls.deleted, scope)
		},
		NotConnected: func(error) bool { return notConnected },
		RecordRun: func(_ context.Context, _ *databricks.WorkspaceClient, scope string, runID int64) error {
			calls.recorded = append(calls.recorded, fmt.Sprintf("%s=%d", scope, runID))
			return nil
		},
		CleanupEnded: func(context.Context, *databricks.WorkspaceClient, time.Duration) {},
		DeleteLocal: func(_ context.Context, session string) {
			calls.deletedLocal = append(calls.deletedLocal, session)
		},
	}
}

func submitting(calls *sessionCalls, err error) sshSubmit {
	return sshSubmit{
		preflight: func(context.Context) error { return nil },
		submit: func(context.Context) (int64, string, error) {
			if err != nil {
				return 0, "", err
			}
			return 42, "", nil
		},
		submitted: func(_ context.Context, runID int64, _ string) {
			calls.submitted = append(calls.submitted, strconv.FormatInt(runID, 10))
		},
	}
}

// exitError returns the error exec reports for a process that exited with code.
func exitError(t *testing.T, code int) error {
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperExit$")
	cmd.Env = append(os.Environ(), "AIR_SSH_TEST_EXIT="+strconv.Itoa(code))
	err := cmd.Run()
	_, ok := errors.AsType[*exec.ExitError](err)
	require.True(t, ok, "want an exit error, got %v", err)
	return err
}

// TestHelperExit is the process exitError runs; it does nothing in a normal test run.
func TestHelperExit(t *testing.T) {
	if code := os.Getenv("AIR_SSH_TEST_EXIT"); code != "" {
		n, _ := strconv.Atoi(code)
		os.Exit(n)
	}
}

func TestRunSSHSessionCleansUpWhatNoSessionUses(t *testing.T) {
	sessionEnded := exitError(t, 1)
	dropped := exitError(t, 255)
	for _, tc := range []struct {
		name         string
		server       SSHServer
		submitErr    error
		connectErr   error
		notConnected bool
		runState     jobs.RunLifeCycleState
		wantErr      error
		want         sessionCalls
	}{
		{
			// As with ssh connect, leaving cancels nothing: the server's idle shutdown or the
			// time limit ends the run, and the user can connect again until then.
			name:       "session ran",
			connectErr: sessionEnded,
			wantErr:    sessionEnded,
			want:       sessionCalls{submitted: []string{"42"}, recorded: []string{"scope-1=42"}},
		},
		{
			name: "session ran cleanly",
			want: sessionCalls{submitted: []string{"42"}, recorded: []string{"scope-1=42"}},
		},
		{
			name:       "connection dropped",
			connectErr: dropped,
			wantErr:    dropped,
			want:       sessionCalls{submitted: []string{"42"}, recorded: []string{"scope-1=42"}},
		},
		{
			name:   "IDE session",
			server: SSHServer{IDE: "vscode"},
			want:   sessionCalls{submitted: []string{"42"}, recorded: []string{"scope-1=42"}},
		},
		{
			name:      "submit fails",
			submitErr: errors.New("usage policy not found"),
			wantErr:   errors.New("usage policy not found"),
			want:      sessionCalls{deleted: []string{"scope-1"}},
		},
		{
			name:         "nobody connected",
			connectErr:   errors.New("the SSH server did not start within 1h0m0s"),
			notConnected: true,
			wantErr:      errors.New("the SSH server did not start within 1h0m0s"),
			want:         sessionCalls{submitted: []string{"42"}, canceled: []string{"42"}, deleted: []string{"scope-1"}, deletedLocal: []string{"air-ssh-1"}, recorded: []string{"scope-1=42"}},
		},
		{
			// The run ended on its own, for example an image without sshd: nothing to cancel.
			name:         "run ended before anyone connected",
			runState:     jobs.RunLifeCycleStateInternalError,
			connectErr:   errors.New("run 42 ended (FAILED)"),
			notConnected: true,
			wantErr:      errors.New("run 42 ended (FAILED)"),
			want:         sessionCalls{submitted: []string{"42"}, deleted: []string{"scope-1"}, deletedLocal: []string{"air-ssh-1"}, recorded: []string{"scope-1=42"}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls sessionCalls
			state := tc.runState
			if state == "" {
				state = jobs.RunLifeCycleStateRunning
			}
			w, tunnel := sessionFixtureInState(t, &calls, tc.connectErr, tc.notConnected, state)

			server := tc.server
			server.Session = "air-ssh-1"
			err := runSSHSession(cmdio.MockDiscard(t.Context()), w, tunnel, server, submitting(&calls, tc.submitErr))

			if tc.wantErr == nil {
				assert.NoError(t, err)
			} else {
				assert.EqualError(t, err, tc.wantErr.Error())
			}
			assert.Equal(t, tc.want, calls)
		})
	}
}

// A run that can't be recorded is stopped before anyone connects, so no live session is ever one
// the cleanup can't see.
func TestRunSSHSessionStopsARunItCannotRecord(t *testing.T) {
	var calls sessionCalls
	w, tunnel := sessionFixture(t, &calls, nil, false)
	tunnel.RecordRun = func(context.Context, *databricks.WorkspaceClient, string, int64) error {
		return errors.New("secrets unavailable")
	}
	connected := false
	tunnel.Connect = func(context.Context, *databricks.WorkspaceClient, SSHServer) error {
		connected = true
		return nil
	}

	err := runSSHSession(cmdio.MockDiscard(t.Context()), w, tunnel, SSHServer{Session: "air-ssh-1"}, submitting(&calls, nil))

	assert.ErrorContains(t, err, "failed to record run 42 in secret scope scope-1: secrets unavailable")
	assert.False(t, connected)
	assert.Equal(t, sessionCalls{canceled: []string{"42"}, deleted: []string{"scope-1"}}, calls)
}

// A workspace where interactive sessions are off fails at the preflight, before anything is
// uploaded or created, and before earlier sessions are cleaned up.
func TestRunSSHSessionDisabledWorkspaceCreatesNothing(t *testing.T) {
	var calls sessionCalls
	w, tunnel := sessionFixture(t, &calls, nil, false)
	var ran []string
	tunnel.Check = func(context.Context, *databricks.WorkspaceClient, SSHServer) error {
		ran = append(ran, "check")
		return nil
	}
	tunnel.Upload = func(context.Context, *databricks.WorkspaceClient, SSHServer) error {
		ran = append(ran, "upload")
		return nil
	}
	tunnel.CreateKeys = func(context.Context, *databricks.WorkspaceClient, SSHServer) (string, error) {
		ran = append(ran, "keys")
		return "scope-1", nil
	}
	tunnel.CleanupEnded = func(context.Context, *databricks.WorkspaceClient, time.Duration) { ran = append(ran, "cleanup") }
	sub := submitting(&calls, nil)
	sub.preflight = func(context.Context) error {
		return sshSubmitError(&configValidationError{fieldErrors: []configFieldError{{Path: "interactive", Code: "UNSUPPORTED"}}})
	}

	err := runSSHSession(cmdio.MockDiscard(t.Context()), w, tunnel, SSHServer{Session: "air-ssh-1"}, sub)

	require.EqualError(t, err, sshNotEnabledMessage)
	assert.Empty(t, ran)
	assert.Equal(t, sessionCalls{}, calls)
}

func TestRunSSHSessionInterrupted(t *testing.T) {
	t.Run("after prepare", func(t *testing.T) {
		var calls sessionCalls
		ctx, cancel := context.WithCancel(cmdio.MockDiscard(t.Context()))
		w, tunnel := sessionFixture(t, &calls, nil, false)
		tunnel.CreateKeys = func(context.Context, *databricks.WorkspaceClient, SSHServer) (string, error) {
			cancel()
			return "scope-1", nil
		}

		err := runSSHSession(ctx, w, tunnel, SSHServer{Session: "air-ssh-0123456789abcdef"}, submitting(&calls, nil))

		require.ErrorIs(t, err, root.ErrAlreadyPrinted)
		assert.Equal(t, sessionCalls{deleted: []string{"scope-1"}}, calls)
	})
	t.Run("after submit", func(t *testing.T) {
		var calls sessionCalls
		ctx, cancel := context.WithCancel(cmdio.MockDiscard(t.Context()))
		w, tunnel := sessionFixture(t, &calls, nil, false)
		sub := submitting(&calls, nil)
		sub.submit = func(context.Context) (int64, string, error) {
			cancel()
			return 42, "", nil
		}

		err := runSSHSession(ctx, w, tunnel, SSHServer{Session: "air-ssh-0123456789abcdef"}, sub)

		require.ErrorIs(t, err, root.ErrAlreadyPrinted)
		assert.Equal(t, sessionCalls{canceled: []string{"42"}, deleted: []string{"scope-1"}}, calls)
	})
	t.Run("after submit, and the cancel fails", func(t *testing.T) {
		// The run stays up, so it keeps its scope, and the scope records the run for the cleanup.
		server := testserver.New(t)
		t.Cleanup(server.Close)
		server.Handle("POST", "/api/2.2/jobs/runs/cancel", func(testserver.Request) any {
			return testserver.Response{StatusCode: 403, Body: map[string]string{"error_code": "PERMISSION_DENIED", "message": "denied"}}
		})
		w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
		require.NoError(t, err)
		var calls sessionCalls
		ctx, cancel := context.WithCancel(cmdio.MockDiscard(t.Context()))
		_, tunnel := sessionFixture(t, &calls, nil, false)
		sub := submitting(&calls, nil)
		sub.submit = func(context.Context) (int64, string, error) {
			cancel()
			return 42, "", nil
		}

		err = runSSHSession(ctx, w, tunnel, SSHServer{Session: "air-ssh-1"}, sub)

		require.ErrorIs(t, err, root.ErrAlreadyPrinted)
		assert.Equal(t, sessionCalls{recorded: []string{"scope-1=42"}}, calls)
	})
}

// A Ctrl-C at the node picker ends only the prompt, so ctx stays live. Nobody connected, so the run
// is canceled and its scope deleted as for any interrupt, and the user is told.
func TestRunSSHSessionInterruptedAtThePicker(t *testing.T) {
	var calls sessionCalls
	var stdout, stderr bytes.Buffer
	ctx := cmdio.InContext(t.Context(), cmdio.NewTestIOWith(strings.NewReader(""), &stdout, &stderr, cmdio.TestOptions{}))
	w, tunnel := sessionFixture(t, &calls, fmt.Errorf("failed to connect: %w", cmdio.ErrCtrlC), true)

	err := runSSHSession(ctx, w, tunnel, SSHServer{Session: "air-ssh-0123456789abcdef"}, submitting(&calls, nil))

	require.ErrorIs(t, err, root.ErrAlreadyPrinted)
	assert.Equal(t, sessionCalls{
		submitted:    []string{"42"},
		canceled:     []string{"42"},
		deleted:      []string{"scope-1"},
		deletedLocal: []string{"air-ssh-0123456789abcdef"},
		recorded:     []string{"scope-1=42"},
	}, calls)
	assert.Contains(t, stderr.String(), interruptedBeforeConnect)
}

func TestPrepareSSHServerOrder(t *testing.T) {
	for _, tc := range []struct {
		name    string
		failAt  string
		wantRan []string
	}{
		{
			name:    "success",
			wantRan: []string{"check", "upload", "keys"},
		},
		{
			// Nothing is created for a session that can't work.
			name:    "check fails",
			failAt:  "check",
			wantRan: []string{"check"},
		},
		{
			// The upload comes first, so its failure leaves no scope behind.
			name:    "upload fails",
			failAt:  "upload",
			wantRan: []string{"check", "upload"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var ran []string
			step := func(name string) error {
				ran = append(ran, name)
				if name == tc.failAt {
					return errors.New(name + " failed")
				}
				return nil
			}
			tunnel := SSHTunnel{
				Check:  func(context.Context, *databricks.WorkspaceClient, SSHServer) error { return step("check") },
				Upload: func(context.Context, *databricks.WorkspaceClient, SSHServer) error { return step("upload") },
				CreateKeys: func(context.Context, *databricks.WorkspaceClient, SSHServer) (string, error) {
					return "scope-1", step("keys")
				},
			}

			scope, err := prepareSSHServer(t.Context(), nil, tunnel, SSHServer{})

			assert.Equal(t, tc.wantRan, ran)
			if tc.failAt != "" {
				assert.ErrorContains(t, err, tc.failAt+" failed")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, "scope-1", scope)
		})
	}
}

func writeSSHConfig(t *testing.T, yaml string) string {
	path := filepath.Join(t.TempDir(), "ssh.yaml")
	require.NoError(t, os.WriteFile(path, []byte(yaml), 0o600))
	return path
}

const sshConfigBase = "experiment_name: smoke-test\ncompute:\n  accelerator_type: GPU_1xH100\n  num_accelerators: 1\n"

func TestLoadSSHRunConfigNeedsNoCommand(t *testing.T) {
	cfg, err := loadSSHRunConfig(t.Context(), writeSSHConfig(t, sshConfigBase), nil)

	require.NoError(t, err)
	assert.Nil(t, cfg.Command)
}

func TestLoadSSHRunConfigRejectsContainers(t *testing.T) {
	yaml := sshConfigBase + "containers:\n  - name: main\n    command: echo hi\n    ranks: [0]\n"

	_, err := loadSSHRunConfig(t.Context(), writeSSHConfig(t, yaml), nil)

	assert.ErrorContains(t, err, "containers cannot be used with air ssh")
}

func TestLoadRunConfigStillRequiresACommand(t *testing.T) {
	_, err := loadRunConfigWithOverrides(t.Context(), writeSSHConfig(t, sshConfigBase), nil)

	assert.ErrorContains(t, err, "command is required")
}

func TestSSHUploadsSetupScriptAndEnvFiles(t *testing.T) {
	yaml := sshConfigBase + "env_variables:\n  FOO: bar\nsecrets:\n  HF_TOKEN: research/hf_token\n"
	cfg, err := loadSSHRunConfig(t.Context(), writeSSHConfig(t, yaml), nil)
	require.NoError(t, err)
	require.NoError(t, makeInteractive(cfg, "air-ssh-0123456789abcdef", "0.290.0", time.Hour, time.Hour))

	items, err := buildArtifacts(cfg)
	require.NoError(t, err)

	byName := map[string][]byte{}
	for _, item := range items {
		byName[item.name] = item.data
	}
	assert.Equal(t, sshSetupCommand, string(byName[commandScriptName]))
	assert.Contains(t, byName, envVarsName)
	assert.Contains(t, string(byName[envVarsName]), sshSessionIDEnvVar)
	assert.Contains(t, byName, secretEnvVarsName)
}

func TestSSHSubmitErrorExplainsInteractiveSessionsOff(t *testing.T) {
	disabled := configFieldError{Path: "interactive", Message: "Interactive sessions are not enabled for this workspace. Remove `interactive` ...", Code: "UNSUPPORTED"}
	other := configFieldError{Path: "compute.num_accelerators", Message: "must be at most 8", Code: "OUT_OF_RANGE"}

	t.Run("alone", func(t *testing.T) {
		err := sshSubmitError(fmt.Errorf("submit: %w", &configValidationError{fieldErrors: []configFieldError{disabled}}))
		assert.EqualError(t, err, sshNotEnabledMessage)
	})
	t.Run("other field errors are kept", func(t *testing.T) {
		err := sshSubmitError(&configValidationError{fieldErrors: []configFieldError{disabled, other}})
		assert.EqualError(t, err, sshNotEnabledMessage+"\n\nconfig validation failed:\n  compute.num_accelerators: must be at most 8")
	})
	t.Run("other errors pass through", func(t *testing.T) {
		limit := &configValidationError{fieldErrors: []configFieldError{{Path: "interactive.time_limit_minutes", Message: "must be at least 60", Code: "OUT_OF_RANGE"}}}
		assert.Same(t, limit, sshSubmitError(limit))
		plain := errors.New("boom")
		assert.Same(t, plain, sshSubmitError(plain))
		assert.NoError(t, sshSubmitError(nil))
	})
}

// stagedRunDir is where the launcher stages a run's files: command.sh, and for an air ssh run
// env_vars.json beside it.
const stagedRunDir = "/Workspace/Users/me@example.com/.air/cli_launch/exp/run_1"

// reconnectServer serves run 42 (nil answers 404) and the staged env_vars.json (nil stages none),
// for the current user me@example.com. Cancel calls are recorded in canceled, when it is not nil.
func reconnectServer(t *testing.T, run *jobs.Run, staged []byte, canceled *[]int64) *databricks.WorkspaceClient {
	server := testserver.New(t)
	t.Cleanup(server.Close)
	// The first handler for a route wins, so the run's answers come before the defaults.
	server.Handle("GET", "/api/2.0/preview/scim/v2/Me", func(testserver.Request) any {
		return map[string]any{"userName": "me@example.com"}
	})
	server.Handle("GET", "/api/2.2/jobs/runs/get", func(testserver.Request) any {
		if run == nil {
			return testserver.Response{StatusCode: 404, Body: map[string]string{"error_code": "RESOURCE_DOES_NOT_EXIST"}}
		}
		return run
	})
	server.Handle("POST", "/api/2.2/jobs/runs/cancel", func(req testserver.Request) any {
		var body jobs.CancelRun
		require.NoError(t, json.Unmarshal(req.Body, &body))
		if canceled != nil {
			*canceled = append(*canceled, body.RunId)
		}
		return map[string]any{}
	})
	testserver.AddDefaultHandlers(server)
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
	require.NoError(t, err)
	if staged != nil {
		fc, err := filer.NewWorkspaceFilesClient(w, stagedRunDir)
		require.NoError(t, err)
		require.NoError(t, fc.Write(t.Context(), envVarsName, bytes.NewReader(staged), filer.CreateParentDirectories))
	}
	return w
}

// sshRunOf is run 42 as an air task of the given creator and state, staged in stagedRunDir.
func sshRunOf(creator string, state jobs.RunLifeCycleState) *jobs.Run {
	return &jobs.Run{
		RunId:           42,
		CreatorUserName: creator,
		State:           &jobs.RunState{LifeCycleState: state},
		Tasks: []jobs.RunTask{{
			TaskKey: "main",
			AiRuntimeTask: &jobs.AiRuntimeTask{
				Deployments: []jobs.DeploymentSpec{{CommandPath: stagedRunDir + "/command.sh"}},
			},
		}},
	}
}

func stagedEnv(t *testing.T, entries ...envVarEntry) []byte {
	data, err := json.Marshal(entries)
	require.NoError(t, err)
	return data
}

func TestReconnectTarget(t *testing.T) {
	session := []envVarEntry{{Name: sshSessionIDEnvVar, Value: "air-ssh-0123456789abcdef"}, {Name: sshCLIVersionEnvVar, Value: "0.290.0"}}
	ended := sshRunOf("me@example.com", jobs.RunLifeCycleStateTerminated)
	ended.State.ResultState = jobs.RunResultStateCanceled
	for _, tc := range []struct {
		name        string
		run         *jobs.Run
		staged      []byte
		wantSession string
		wantVersion string
		wantErr     string
	}{
		{
			name:        "running air ssh session",
			run:         sshRunOf("me@example.com", jobs.RunLifeCycleStateRunning),
			staged:      stagedEnv(t, session...),
			wantSession: "air-ssh-0123456789abcdef",
			wantVersion: "0.290.0",
		},
		{
			name:    "no such run",
			wantErr: "run 42 does not exist",
		},
		{
			name:    "not an AI Runtime run",
			run:     &jobs.Run{RunId: 42, CreatorUserName: "me@example.com", State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateRunning}, Tasks: []jobs.RunTask{{TaskKey: "main"}}},
			wantErr: "run 42 is not an AI Runtime run",
		},
		{
			// Its first session is still waiting on it and cancels it if that session doesn't
			// connect.
			name:    "still starting",
			run:     sshRunOf("me@example.com", jobs.RunLifeCycleStatePending),
			staged:  stagedEnv(t, session...),
			wantErr: "cannot reconnect: run 42 is PENDING, not running yet; connect from the session that started it, or stop the run: databricks air cancel 42",
		},
		{
			name:    "queued",
			run:     sshRunOf("me@example.com", jobs.RunLifeCycleStateQueued),
			staged:  stagedEnv(t, session...),
			wantErr: "cannot reconnect: run 42 is QUEUED, not running yet; connect from the session that started it, or stop the run: databricks air cancel 42",
		},
		{
			name:    "terminating",
			run:     sshRunOf("me@example.com", jobs.RunLifeCycleStateTerminating),
			staged:  stagedEnv(t, session...),
			wantErr: "cannot reconnect: run 42 is terminating",
		},
		{
			name:    "started by someone else",
			run:     sshRunOf("other@example.com", jobs.RunLifeCycleStateRunning),
			staged:  stagedEnv(t, session...),
			wantErr: "run 42 was started by other@example.com, not by you",
		},
		{
			name:    "terminated",
			run:     ended,
			staged:  stagedEnv(t, session...),
			wantErr: "cannot reconnect: run 42 ended (CANCELED)",
		},
		{
			name:    "air run without an air ssh session",
			run:     sshRunOf("me@example.com", jobs.RunLifeCycleStateRunning),
			wantErr: "run 42 is not an air ssh session",
		},
		{
			name:    "env vars without a session",
			run:     sshRunOf("me@example.com", jobs.RunLifeCycleStateRunning),
			staged:  stagedEnv(t, envVarEntry{Name: sshCLIVersionEnvVar, Value: "0.290.0"}),
			wantErr: "run 42 is not an air ssh session",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := reconnectServer(t, tc.run, tc.staged, nil)

			gotSession, gotVersion, _, err := reconnectTarget(t.Context(), w, 42)

			if tc.wantErr != "" {
				assert.EqualError(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantSession, gotSession)
			assert.Equal(t, tc.wantVersion, gotVersion)
		})
	}
}

// The session a reconnect reads is the one the first session staged, whatever the first session
// wrote: the reconnect parses the same file.
func TestReconnectReadsTheSessionTheFirstSessionStaged(t *testing.T) {
	cfg, err := loadSSHRunConfig(t.Context(), writeSSHConfig(t, sshConfigBase), nil)
	require.NoError(t, err)
	require.NoError(t, makeInteractive(cfg, "air-ssh-fedcba9876543210", "0.290.0", time.Hour, time.Hour))
	items, err := buildArtifacts(cfg)
	require.NoError(t, err)
	var staged []byte
	for _, item := range items {
		if item.name == envVarsName {
			staged = item.data
		}
	}
	require.NotNil(t, staged)
	w := reconnectServer(t, sshRunOf("me@example.com", jobs.RunLifeCycleStateRunning), staged, nil)

	session, version, _, err := reconnectTarget(t.Context(), w, 42)

	require.NoError(t, err)
	assert.Equal(t, "air-ssh-fedcba9876543210", session)
	assert.Equal(t, "0.290.0", version)
}

func TestReconnectRunAttachesWithTheRunsSession(t *testing.T) {
	var canceled []int64
	w := reconnectServer(t, sshRunOf("me@example.com", jobs.RunLifeCycleStateRunning), stagedEnv(t,
		envVarEntry{Name: sshSessionIDEnvVar, Value: "air-ssh-0123456789abcdef"},
		envVarEntry{Name: sshCLIVersionEnvVar, Value: "0.290.0"},
	), &canceled)
	var got SSHServer
	tunnel := SSHTunnel{
		Check: func(context.Context, *databricks.WorkspaceClient, SSHServer) error { return nil },
		Connect: func(_ context.Context, _ *databricks.WorkspaceClient, s SSHServer) error {
			got = s
			return errors.New("no session")
		},
		NotConnected: func(error) bool { return true },
	}

	err := reconnectRun(cmdio.MockDiscard(t.Context()), w, tunnel, 42, SSHServer{IDE: "vscode", Node: 2})

	// The attach uses the session and CLI version of the run.
	assert.EqualError(t, err, "no session")
	assert.Equal(t, "air-ssh-0123456789abcdef", got.Session)
	assert.Equal(t, "0.290.0", got.Version)
	assert.True(t, got.Reconnect)
	assert.Equal(t, "vscode", got.IDE)
	assert.Equal(t, 2, got.Node)
	// A failed reconnect leaves the run up for the next one.
	assert.Empty(t, canceled)
}

func TestReconnectRunInterruptedBeforeConnecting(t *testing.T) {
	var canceled []int64
	w := reconnectServer(t, sshRunOf("me@example.com", jobs.RunLifeCycleStateRunning), stagedEnv(t,
		envVarEntry{Name: sshSessionIDEnvVar, Value: "air-ssh-0123456789abcdef"},
		envVarEntry{Name: sshCLIVersionEnvVar, Value: "0.290.0"},
	), &canceled)
	ctx, interrupt := context.WithCancel(cmdio.MockDiscard(t.Context()))
	tunnel := SSHTunnel{
		Check: func(context.Context, *databricks.WorkspaceClient, SSHServer) error { return nil },
		Connect: func(context.Context, *databricks.WorkspaceClient, SSHServer) error {
			interrupt()
			return errors.New("connect interrupted")
		},
		NotConnected: func(error) bool { return true },
	}
	var out bytes.Buffer
	ctx = cmdio.InContext(ctx, cmdio.NewTestIO(nil, &out, &out))

	err := reconnectRun(ctx, w, tunnel, 42, SSHServer{})

	// The run is left up, and the interrupt is reported as one, not as a connect error.
	assert.ErrorIs(t, err, root.ErrAlreadyPrinted)
	assert.Contains(t, out.String(), interruptedBeforeConnect)
	assert.Empty(t, canceled)
}

// A reconnect whose stored key pair can't be used says exactly how to stop the session and start
// a new one, with the run ID and the profile.
func TestReconnectRunGivesTheCommandsWhenItCannotReconnect(t *testing.T) {
	w := reconnectServer(t, sshRunOf("me@example.com", jobs.RunLifeCycleStateRunning), stagedEnv(t,
		envVarEntry{Name: sshSessionIDEnvVar, Value: "air-ssh-0123456789abcdef"},
		envVarEntry{Name: sshCLIVersionEnvVar, Value: "0.290.0"},
	), nil)
	w.Config.Profile = "staging"
	gone := fmt.Errorf("secret scope s holds no SSH key pair: %w", keys.ErrCannotReconnect)
	tunnel := SSHTunnel{
		Check:        func(context.Context, *databricks.WorkspaceClient, SSHServer) error { return nil },
		Connect:      func(context.Context, *databricks.WorkspaceClient, SSHServer) error { return gone },
		NotConnected: func(error) bool { return true },
	}

	err := reconnectRun(cmdio.MockDiscard(t.Context()), w, tunnel, 42, SSHServer{})

	assert.EqualError(t, err, "secret scope s holds no SSH key pair: this session cannot reconnect\n"+
		"Stop the session: databricks air cancel 42 -p staging\n"+
		"Then start a new one, which gets a new key pair: databricks air ssh -f FILE -p staging")
	assert.ErrorIs(t, err, keys.ErrCannotReconnect)
}

// A refused reconnect to a run that has ended removes this machine's copy of the session's files,
// and runs the cleanup that deletes the session's scope. A run refused for any other reason keeps
// its session's files: it may still be in use.
func TestReconnectRunRefusalCleansUpOnlyAnEndedRun(t *testing.T) {
	ended := sshRunOf("me@example.com", jobs.RunLifeCycleStateTerminated)
	ended.State.ResultState = jobs.RunResultStateCanceled
	staged := []envVarEntry{
		{Name: sshSessionIDEnvVar, Value: "air-ssh-0123456789abcdef"},
		{Name: sshCLIVersionEnvVar, Value: "0.290.0"},
	}
	for _, tc := range []struct {
		name        string
		run         *jobs.Run
		wantErr     string
		wantCleanup bool
	}{
		{
			name:        "ended",
			run:         ended,
			wantErr:     "cannot reconnect: run 42 ended (CANCELED)",
			wantCleanup: true,
		},
		{
			// Its server still serves clients, such as an IDE window here, until it ends.
			name:    "terminating",
			run:     sshRunOf("me@example.com", jobs.RunLifeCycleStateTerminating),
			wantErr: "cannot reconnect: run 42 is terminating",
		},
		{
			name:    "still starting",
			run:     sshRunOf("me@example.com", jobs.RunLifeCycleStatePending),
			wantErr: "cannot reconnect: run 42 is PENDING, not running yet",
		},
		{
			name:    "someone else's",
			run:     sshRunOf("other@example.com", jobs.RunLifeCycleStateTerminated),
			wantErr: "run 42 was started by other@example.com, not by you",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := reconnectServer(t, tc.run, stagedEnv(t, staged...), nil)
			var deleted []string
			cleanedUp := false
			tunnel := SSHTunnel{
				DeleteLocal:  func(_ context.Context, session string) { deleted = append(deleted, session) },
				CleanupEnded: func(context.Context, *databricks.WorkspaceClient, time.Duration) { cleanedUp = true },
			}

			err := reconnectRun(cmdio.MockDiscard(t.Context()), w, tunnel, 42, SSHServer{Timeout: time.Hour})

			assert.ErrorContains(t, err, tc.wantErr)
			assert.Equal(t, tc.wantCleanup, cleanedUp)
			if tc.wantCleanup {
				assert.Equal(t, []string{"air-ssh-0123456789abcdef"}, deleted)
			} else {
				assert.Empty(t, deleted)
			}
		})
	}
}

// A Ctrl-C while the run is being read reports the interrupt, as the later steps do.
func TestReconnectRunInterruptedWhileReadingTheRun(t *testing.T) {
	w := reconnectServer(t, sshRunOf("me@example.com", jobs.RunLifeCycleStateRunning), stagedEnv(t,
		envVarEntry{Name: sshSessionIDEnvVar, Value: "air-ssh-0123456789abcdef"},
		envVarEntry{Name: sshCLIVersionEnvVar, Value: "0.290.0"},
	), nil)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var out bytes.Buffer
	ctx = cmdio.InContext(ctx, cmdio.NewTestIO(nil, &out, &out))

	err := reconnectRun(ctx, w, SSHTunnel{}, 42, SSHServer{})

	assert.ErrorIs(t, err, root.ErrAlreadyPrinted)
	assert.Contains(t, out.String(), interruptedBeforeConnect)
}

func TestReconnectRunPrintsNoHintsWhenItNeverConnected(t *testing.T) {
	var canceled []int64
	w := reconnectServer(t, sshRunOf("me@example.com", jobs.RunLifeCycleStateRunning), stagedEnv(t,
		envVarEntry{Name: sshSessionIDEnvVar, Value: "air-ssh-0123456789abcdef"},
		envVarEntry{Name: sshCLIVersionEnvVar, Value: "0.290.0"},
	), &canceled)
	tunnel := SSHTunnel{
		Check:        func(context.Context, *databricks.WorkspaceClient, SSHServer) error { return nil },
		Connect:      func(context.Context, *databricks.WorkspaceClient, SSHServer) error { return errors.New("no SSH key") },
		NotConnected: func(error) bool { return true },
	}
	var out bytes.Buffer
	ctx := cmdio.InContext(t.Context(), cmdio.NewTestIO(nil, &out, &out))

	err := reconnectRun(ctx, w, tunnel, 42, SSHServer{})

	assert.EqualError(t, err, "no SSH key")
	assert.NotContains(t, out.String(), "The run stays up until its time limit")
	assert.NotContains(t, out.String(), "The run ends once no client")
	assert.NotContains(t, out.String(), "To reconnect")
	assert.Empty(t, canceled)
}

func TestReconnectRunHintsAfterASession(t *testing.T) {
	var canceled []int64
	w := reconnectServer(t, sshRunOf("me@example.com", jobs.RunLifeCycleStateRunning), stagedEnv(t,
		envVarEntry{Name: sshSessionIDEnvVar, Value: "air-ssh-0123456789abcdef"},
		envVarEntry{Name: sshCLIVersionEnvVar, Value: "0.290.0"},
	), &canceled)
	connected := false
	tunnel := SSHTunnel{
		Check: func(context.Context, *databricks.WorkspaceClient, SSHServer) error { return nil },
		Connect: func(context.Context, *databricks.WorkspaceClient, SSHServer) error {
			connected = true
			return nil
		},
		NotConnected: func(error) bool { return false },
	}
	var out bytes.Buffer
	ctx := cmdio.InContext(t.Context(), cmdio.NewTestIO(nil, &out, &out))

	require.NoError(t, reconnectRun(ctx, w, tunnel, 42, SSHServer{}))

	// The reconnect connected, and says how to stop the run and reconnect again. The staged env has
	// no idle delay, so the run was started with --time-limit.
	assert.True(t, connected)
	assert.Contains(t, out.String(), "The run stays up until its time limit. To stop it now: databricks air cancel 42")
	assert.Contains(t, out.String(), "To reconnect: databricks air ssh --run 42\n")

	// A reconnect to another node hints that node again.
	out.Reset()
	require.NoError(t, reconnectRun(ctx, w, tunnel, 42, SSHServer{Node: 2, IDE: "vscode"}))
	assert.Contains(t, out.String(), "To reconnect, open the IDE again. For a terminal: databricks air ssh --run 42 --node 2")
}

// A reconnect, perhaps from another machine, removes that machine's copy of the session's files
// once the run is over: a later cleanup there finds no scope to match them with.
func TestReconnectRunDeletesLocalFilesOnceTheRunEnded(t *testing.T) {
	run := sshRunOf("me@example.com", jobs.RunLifeCycleStateRunning)
	w := reconnectServer(t, run, stagedEnv(t,
		envVarEntry{Name: sshSessionIDEnvVar, Value: "air-ssh-0123456789abcdef"},
		envVarEntry{Name: sshCLIVersionEnvVar, Value: "0.290.0"},
	), nil)
	var deleted []string
	tunnel := SSHTunnel{
		Check: func(context.Context, *databricks.WorkspaceClient, SSHServer) error { return nil },
		Connect: func(context.Context, *databricks.WorkspaceClient, SSHServer) error {
			// The run ends during the session, for example at its time limit.
			run.State = &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateTerminated}
			return nil
		},
		NotConnected: func(error) bool { return false },
		DeleteLocal:  func(_ context.Context, session string) { deleted = append(deleted, session) },
	}

	require.NoError(t, reconnectRun(cmdio.MockDiscard(t.Context()), w, tunnel, 42, SSHServer{}))

	assert.Equal(t, []string{"air-ssh-0123456789abcdef"}, deleted)
}

func TestRunSSHSessionHintsReconnect(t *testing.T) {
	var calls sessionCalls
	w, tunnel := sessionFixture(t, &calls, nil, false)
	var out bytes.Buffer
	ctx := cmdio.InContext(t.Context(), cmdio.NewTestIO(nil, &out, &out))

	// The run outlives the session, so there is something to reconnect to.
	require.NoError(t, runSSHSession(ctx, w, tunnel, SSHServer{Session: "air-ssh-0123456789abcdef"}, submitting(&calls, nil)))

	assert.Contains(t, out.String(), "The run ends once no client has been connected for 10 minutes, or at its time limit. To stop it now: databricks air cancel 42")
	assert.Contains(t, out.String(), "To reconnect: databricks air ssh --run 42")
	assert.Empty(t, calls.canceled)
}

// After `air ssh --node 1`, the reconnect hint names the node, so the copied command reaches the
// node the session was on rather than node 0.
func TestRunSSHSessionHintsReconnectToTheNode(t *testing.T) {
	var calls sessionCalls
	w, tunnel := sessionFixture(t, &calls, nil, false)
	var out bytes.Buffer
	ctx := cmdio.InContext(t.Context(), cmdio.NewTestIO(nil, &out, &out))

	require.NoError(t, runSSHSession(ctx, w, tunnel, SSHServer{Session: "air-ssh-0123456789abcdef", Node: 1}, submitting(&calls, nil)))

	assert.Contains(t, out.String(), "To reconnect: databricks air ssh --run 42 --node 1")
}

// A node picked in the picker, like one passed with --node, is named in the reconnect hint, after
// a first session and after a --run reconnect.
func TestReconnectHintNamesThePickedNode(t *testing.T) {
	pickTwo := func(context.Context, int) (int, error) { return 2, nil }
	connectAndPick := func(_ context.Context, _ *databricks.WorkspaceClient, server SSHServer) error {
		_, err := server.ChooseNode(t.Context(), 3)
		return err
	}

	var calls sessionCalls
	w, tunnel := sessionFixture(t, &calls, nil, false)
	tunnel.Connect = connectAndPick
	var out bytes.Buffer
	ctx := cmdio.InContext(t.Context(), cmdio.NewTestIO(nil, &out, &out))
	require.NoError(t, runSSHSession(ctx, w, tunnel, SSHServer{Session: "air-ssh-0123456789abcdef", ChooseNode: pickTwo}, submitting(&calls, nil)))
	assert.Contains(t, out.String(), "To reconnect: databricks air ssh --run 42 --node 2")

	rw := reconnectServer(t, sshRunOf("me@example.com", jobs.RunLifeCycleStateRunning), stagedEnv(t,
		envVarEntry{Name: sshSessionIDEnvVar, Value: "air-ssh-0123456789abcdef"},
		envVarEntry{Name: sshCLIVersionEnvVar, Value: "0.290.0"},
	), nil)
	rtunnel := SSHTunnel{
		Check:        func(context.Context, *databricks.WorkspaceClient, SSHServer) error { return nil },
		Connect:      connectAndPick,
		NotConnected: func(error) bool { return false },
	}
	out.Reset()
	require.NoError(t, reconnectRun(ctx, rw, rtunnel, 42, SSHServer{ChooseNode: pickTwo}))
	assert.Contains(t, out.String(), "To reconnect: databricks air ssh --run 42 --node 2")
}

// The first session sends the idle delay only without --time-limit, so its presence in the staged
// env says how long the run outlives a reconnect.
func TestReconnectTargetReadsWhetherTheRunHasATimeLimit(t *testing.T) {
	base := []envVarEntry{{Name: sshSessionIDEnvVar, Value: "air-ssh-0123456789abcdef"}, {Name: sshCLIVersionEnvVar, Value: "0.290.0"}}

	w := reconnectServer(t, sshRunOf("me@example.com", jobs.RunLifeCycleStateRunning), stagedEnv(t, append(base, envVarEntry{Name: sshShutdownDelayEnvVar, Value: "600"})...), nil)
	_, _, timeLimitSet, err := reconnectTarget(t.Context(), w, 42)
	require.NoError(t, err)
	assert.False(t, timeLimitSet)

	w = reconnectServer(t, sshRunOf("me@example.com", jobs.RunLifeCycleStateRunning), stagedEnv(t, base...), nil)
	_, _, timeLimitSet, err = reconnectTarget(t.Context(), w, 42)
	require.NoError(t, err)
	assert.True(t, timeLimitSet)
}

func TestSSHRequiresFileOrRunIsUsageError(t *testing.T) {
	cmd := withOutput(newSSHCommand(SSHTunnel{}), flags.OutputText)
	cmd.SetContext(cmdio.MockDiscard(t.Context()))
	err := cmd.PreRunE(cmd, nil)
	require.EqualError(t, err, "pass either -f FILE to start a session or --run RUN_ID to reconnect to one")
	assert.Equal(t, exitcode.Usage, root.ExitStatus(err))
}

func TestSSHFlagChecksAreUsageErrors(t *testing.T) {
	for _, flagValues := range [][]string{
		{"--auto-approve"},
		{"--skip-settings-check"},
		{"--node", "-1"},
		// Checked after the config loads, so the file must exist.
		{"--startup-timeout", "0s"},
		{"--time-limit", "-1h"},
	} {
		cmd := withOutput(newSSHCommand(SSHTunnel{}), flags.OutputText)
		cmd.SetContext(cmdio.MockDiscard(t.Context()))
		file := writeConfigFile(t, "ssh.yaml", sshUsageTestConfig)
		require.NoError(t, cmd.ParseFlags(append([]string{"-f", file}, flagValues...)))
		err := cmd.RunE(cmd, nil)
		require.Error(t, err, flagValues)
		assert.Equal(t, exitcode.Usage, root.ExitStatus(err), "%v: %v", flagValues, err)
	}
}

const sshUsageTestConfig = "experiment_name: my-run\ncompute:\n  accelerator_type: GPU_1xH100\n  num_accelerators: 1\n"

// A config that sets a name air ssh reserves is input to fix too, rejected with the flag checks.
func TestSSHReservedConfigNamesAreUsageErrors(t *testing.T) {
	for _, extra := range []string{
		"env_variables:\n  DATABRICKS_AIR_SSH_SESSION_ID: x\n",
		"secrets:\n  DATABRICKS_AIR_SSH_CLI_VERSION: s/k\n",
	} {
		cmd := withOutput(newSSHCommand(SSHTunnel{}), flags.OutputText)
		cmd.SetContext(cmdio.MockDiscard(t.Context()))
		require.NoError(t, cmd.ParseFlags([]string{"-f", writeConfigFile(t, "ssh.yaml", sshUsageTestConfig+extra)}))
		err := cmd.RunE(cmd, nil)
		require.ErrorContains(t, err, "air ssh sets it")
		assert.Equal(t, exitcode.Usage, root.ExitStatus(err), err)
	}
}
