package aircmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMakeInteractive(t *testing.T) {
	cfg := &runConfig{EnvVariables: map[string]string{"FOO": "bar"}}

	require.NoError(t, makeInteractive(cfg, "air-ssh-1", "0.290.0", 90*time.Second, time.Hour))

	assert.Equal(t, map[string]string{
		"FOO":                            "bar",
		"DATABRICKS_AIR_SSH_SESSION_ID":  "air-ssh-1",
		"DATABRICKS_AIR_SSH_CLI_VERSION": "0.290.0",
	}, cfg.EnvVariables)
	// An interactive session is never retried.
	assert.Equal(t, 0, *cfg.MaxRetries)
	require.NotNil(t, cfg.Command)
	assert.Equal(t, sshSetupCommand, *cfg.Command)
	// Rounded up to whole minutes.
	assert.Equal(t, map[string]any{"time_limit_minutes": int64(2)}, cfg.interactive.body())
}

func TestMakeInteractiveLeavesDefaultTimeLimitToServer(t *testing.T) {
	cfg := &runConfig{}

	require.NoError(t, makeInteractive(cfg, "air-ssh-1", "0.290.0", 0, time.Hour))

	assert.Equal(t, map[string]any{}, cfg.interactive.body())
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
			name:    "idempotency token",
			cfg:     runConfig{IdempotencyToken: new("tok")},
			wantErr: "idempotency_token cannot be used with air ssh",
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
			assert.ErrorContains(t, makeInteractive(&tc.cfg, "air-ssh-1", "0.290.0", tc.limit, time.Hour), tc.wantErr)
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

	cancelSessionRun(ctx, w, 42, "which no session connected to")

	assert.Equal(t, int64(42), canceled)
}

func TestAirCancelCommand(t *testing.T) {
	// The hint must reach the workspace the run was submitted to.
	assert.Equal(t, "databricks air cancel 42 -p staging", airCancelCommand("staging", "42"))
	assert.Equal(t, "databricks air cancel 42", airCancelCommand("", "42"))
	assert.Equal(t, "databricks air cancel 42 -p 'my profile'", airCancelCommand("my profile", "42"))
}

func TestMakeInteractiveRejectsNonPositiveStartupTimeout(t *testing.T) {
	assert.ErrorContains(t, makeInteractive(&runConfig{}, "air-ssh-1", "0.290.0", 0, 0), "--startup-timeout must be positive, got 0s")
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

			assert.ErrorContains(t, runAliveCheck(w, 42)(t.Context()), "cannot read run 42")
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

	assert.NoError(t, runAliveCheck(w, 42)(t.Context()))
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

	assert.EqualError(t, runAliveCheck(w, 42)(t.Context()), "run 42 ended (FAILED): USER_ERROR SSH_SERVER_START_FAILED: the image has no runnable /usr/sbin/sshd")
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
		CleanupEnded: func(context.Context, *databricks.WorkspaceClient) {},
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

// signalError returns the error exec reports for a process a real sig killed. Unix only.
func signalError(t *testing.T, sig syscall.Signal) error {
	if runtime.GOOS == "windows" {
		t.Skip("signals can't end a process on Windows")
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperExit$")
	cmd.Env = append(os.Environ(), "AIR_SSH_TEST_SIGNAL="+strconv.Itoa(int(sig)))
	err := cmd.Run()
	got, ok := sshKilledBy(err)
	require.True(t, ok, "want a process killed by a signal, got %v", err)
	require.Equal(t, sig, got)
	return err
}

// TestHelperExit is the process exitError and signalError run; it does nothing in a normal test
// run.
func TestHelperExit(t *testing.T) {
	if code := os.Getenv("AIR_SSH_TEST_EXIT"); code != "" {
		n, _ := strconv.Atoi(code)
		os.Exit(n)
	}
	if sig := os.Getenv("AIR_SSH_TEST_SIGNAL"); sig != "" {
		n, _ := strconv.Atoi(sig)
		p, _ := os.FindProcess(os.Getpid())
		_ = p.Signal(syscall.Signal(n))
		time.Sleep(time.Minute)
	}
}

// ssh can die of a closed terminal's SIGHUP before this process cancels its context. That still
// keeps the run; ssh dying of a Ctrl-C (SIGINT, a remote command with no tty) is leaving.
func TestRunSSHSessionSSHKilledBySignal(t *testing.T) {
	kept := sessionCalls{submitted: []string{"42"}, recorded: []string{"scope-1=42"}}
	ended := sessionCalls{submitted: []string{"42"}, canceled: []string{"42"}, deleted: []string{"scope-1"}, deletedLocal: []string{"air-ssh-1"}, recorded: []string{"scope-1=42"}}
	for _, tc := range []struct {
		name string
		sig  syscall.Signal
		want sessionCalls
	}{
		{name: "hangup", sig: syscall.SIGHUP, want: kept},
		{name: "terminate", sig: syscall.SIGTERM, want: kept},
		{name: "kill", sig: syscall.SIGKILL, want: kept},
		{name: "interrupt", sig: syscall.SIGINT, want: ended},
	} {
		t.Run(tc.name, func(t *testing.T) {
			killed := signalError(t, tc.sig)
			var calls sessionCalls
			// ctx is not canceled: ssh died before this process saw the signal.
			w, tunnel := sessionFixture(t, &calls, killed, false)

			err := runSSHSession(cmdio.MockDiscard(t.Context()), w, tunnel, SSHServer{Session: "air-ssh-1"}, submitting(&calls, nil))

			assert.Equal(t, killed, err)
			assert.Equal(t, tc.want, calls)
		})
	}
}

// A run that couldn't be canceled stays up, so it keeps its scope and local files.
func TestRunSSHSessionFailedCancelKeepsTheScope(t *testing.T) {
	server := testserver.New(t)
	t.Cleanup(server.Close)
	server.Handle("POST", "/api/2.2/jobs/runs/cancel", func(testserver.Request) any {
		return testserver.Response{StatusCode: 500, Body: map[string]string{"error_code": "INTERNAL_ERROR", "message": "unavailable"}}
	})
	server.Handle("GET", "/api/2.2/jobs/runs/get", func(testserver.Request) any {
		return jobs.Run{RunId: 42, State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateRunning}}
	})
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
	require.NoError(t, err)
	var calls sessionCalls
	_, tunnel := sessionFixture(t, &calls, nil, false)

	require.NoError(t, runSSHSession(cmdio.MockDiscard(t.Context()), w, tunnel, SSHServer{Session: "air-ssh-1"}, submitting(&calls, nil)))

	assert.Equal(t, sessionCalls{submitted: []string{"42"}, recorded: []string{"scope-1=42"}}, calls)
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
			// The user left a terminal session with no time limit of their own: nothing else will
			// use the run.
			name:       "user left the session",
			connectErr: sessionEnded,
			wantErr:    sessionEnded,
			want:       sessionCalls{submitted: []string{"42"}, canceled: []string{"42"}, deleted: []string{"scope-1"}, deletedLocal: []string{"air-ssh-1"}, recorded: []string{"scope-1=42"}},
		},
		{
			name: "user left cleanly",
			want: sessionCalls{submitted: []string{"42"}, canceled: []string{"42"}, deleted: []string{"scope-1"}, deletedLocal: []string{"air-ssh-1"}, recorded: []string{"scope-1=42"}},
		},
		{
			// --time-limit keeps the run, for the work the user left in it.
			name:       "user left a session with a time limit",
			server:     SSHServer{TimeLimitSet: true},
			connectErr: sessionEnded,
			wantErr:    sessionEnded,
			want:       sessionCalls{submitted: []string{"42"}, recorded: []string{"scope-1=42"}},
		},
		{
			// A dropped connection keeps the run, whose work may still be there.
			name:       "connection dropped",
			connectErr: dropped,
			wantErr:    dropped,
			want:       sessionCalls{submitted: []string{"42"}, recorded: []string{"scope-1=42"}},
		},
		{
			// An IDE reconnects through its own ProxyCommand, so its run stays.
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
	tunnel.CleanupEnded = func(context.Context, *databricks.WorkspaceClient) { ran = append(ran, "cleanup") }
	sub := submitting(&calls, nil)
	sub.preflight = func(context.Context) error {
		return sshSubmitError(&configValidationError{fieldErrors: []configFieldError{{Path: "interactive", Code: "UNSUPPORTED"}}})
	}

	err := runSSHSession(cmdio.MockDiscard(t.Context()), w, tunnel, SSHServer{Session: "air-ssh-1"}, sub)

	require.EqualError(t, err, sshNotEnabledMessage)
	assert.Empty(t, ran)
	assert.Equal(t, sessionCalls{}, calls)
}

// Closing the terminal (SIGHUP) or a kill (SIGTERM) ends ssh with a signal, not 255, but the user
// didn't choose to leave: the run's work may still be there, so it stays. A Ctrl-C that reaches
// the CLI, as with a remote command and no tty, is the user leaving.
func TestRunSSHSessionSignalAfterConnecting(t *testing.T) {
	kept := sessionCalls{submitted: []string{"42"}, recorded: []string{"scope-1=42"}}
	ended := sessionCalls{submitted: []string{"42"}, canceled: []string{"42"}, deleted: []string{"scope-1"}, deletedLocal: []string{"air-ssh-1"}, recorded: []string{"scope-1=42"}}
	for _, tc := range []struct {
		name string
		sig  os.Signal
		want sessionCalls
	}{
		{name: "closed terminal", sig: syscall.SIGHUP, want: kept},
		{name: "killed", sig: syscall.SIGTERM, want: kept},
		{name: "ctrl-c", sig: os.Interrupt, want: ended},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls sessionCalls
			ctx, cancel := context.WithCancelCause(cmdio.MockDiscard(t.Context()))
			w, tunnel := sessionFixture(t, &calls, nil, false)
			killed := exitError(t, 1)
			tunnel.Connect = func(context.Context, *databricks.WorkspaceClient, SSHServer) error {
				cancel(signalCause{tc.sig})
				return killed
			}

			err := runSSHSession(ctx, w, tunnel, SSHServer{Session: "air-ssh-1"}, submitting(&calls, nil))

			assert.Equal(t, killed, err)
			assert.Equal(t, tc.want, calls)
		})
	}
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

		err := runSSHSession(ctx, w, tunnel, SSHServer{Session: "air-ssh-1"}, submitting(&calls, nil))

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

		err := runSSHSession(ctx, w, tunnel, SSHServer{Session: "air-ssh-1"}, sub)

		require.ErrorIs(t, err, root.ErrAlreadyPrinted)
		assert.Equal(t, sessionCalls{canceled: []string{"42"}, deleted: []string{"scope-1"}}, calls)
	})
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
	require.NoError(t, makeInteractive(cfg, "air-ssh-1", "0.290.0", time.Hour, time.Hour))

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

func TestPreflightValidateReturnsTheServersFieldErrors(t *testing.T) {
	srv := validateServer(t, http.StatusOK, `{"errors":[{"path":"interactive","message":"Interactive sessions are not enabled for this workspace.","code":"UNSUPPORTED"}]}`, nil)
	_, err := preflightValidate(t.Context(), validationTestWorkspaceClient(t, srv.URL), baseRunConfig(), "/Workspace/Users/me/cmd.sh", nil, "token")
	assert.EqualError(t, sshSubmitError(err), sshNotEnabledMessage)
}
