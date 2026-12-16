package sandbox

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/experimental/ssh/sandbox/internal/sandboxexec"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/databricks-sdk-go"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// execTestServer serves the sandbox REST API and the command-execution gRPC service.
type execTestServer struct {
	mu         sync.Mutex
	requests   []*sandboxexec.ExecuteCommandRequest
	terminated []string
	syncBodies []map[string]any
	// events is the stream ExecuteCommand sends after the start event.
	events       []*sandboxexec.ProcessEvent
	streamErr    error
	syncResponse string
	// sent, when set, is called after the events are sent; the stream then stays
	// open until the client goes away.
	sent func()
	// skipStart omits the start event, as for a command that never started.
	skipStart bool
	// sandboxState is the state GetSandbox reports; empty means running.
	sandboxState string
	// attach serves AttachCommand and rest serves the requests serveREST doesn't.
	attach grpc.StreamHandler
	rest   http.HandlerFunc
}

func (s *execTestServer) execute(_ any, stream grpc.ServerStream) error {
	request := new(sandboxexec.ExecuteCommandRequest)
	if err := stream.RecvMsg(request); err != nil {
		return err
	}
	s.mu.Lock()
	s.requests = append(s.requests, request)
	s.mu.Unlock()
	events := s.events
	if !s.skipStart {
		start := &sandboxexec.ProcessEvent{Event: &sandboxexec.ProcessEvent_Start{Start: &sandboxexec.StartEvent{CommandId: request.CommandId}}}
		events = append([]*sandboxexec.ProcessEvent{start}, events...)
	}
	for i, event := range events {
		if err := stream.SendMsg(&sandboxexec.ExecuteCommandResponse{ProcessEvent: event, SequenceNumber: new(int64(i + 1))}); err != nil {
			return err
		}
	}
	if s.sent != nil {
		s.sent()
		<-stream.Context().Done()
	}
	return s.streamErr
}

func (s *execTestServer) terminate(_ any, _ context.Context, decode func(any) error, _ grpc.UnaryServerInterceptor) (any, error) {
	request := new(sandboxexec.TerminateCommandRequest)
	if err := decode(request); err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.terminated = append(s.terminated, request.GetCommandId())
	s.mu.Unlock()
	return &sandboxexec.TerminateCommandResponse{}, nil
}

func (s *execTestServer) serveREST(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/api/2.0/sandboxes/test":
		state := s.sandboxState
		if state == "" {
			state = "SANDBOX_STATE_RUNNING"
		}
		_, _ = fmt.Fprintf(w, `{"name":"sandboxes/test","status":{"state":%q}}`, state)
	case "/api/2.0/sandbox-exec/sandboxes/test/exec-sync":
		body := map[string]any{}
		_ = json.NewDecoder(r.Body).Decode(&body)
		s.mu.Lock()
		s.syncBodies = append(s.syncBodies, body)
		s.mu.Unlock()
		_, _ = io.WriteString(w, s.syncResponse)
	default:
		if s.rest != nil {
			s.rest(w, r)
			return
		}
		_, _ = io.WriteString(w, `{}`)
	}
}

func newExecTestWorkspace(t *testing.T, server *execTestServer) *databricks.WorkspaceClient {
	t.Helper()
	rpc := grpc.NewServer()
	streams := []grpc.StreamDesc{{StreamName: "ExecuteCommand", ServerStreams: true, Handler: server.execute}}
	if server.attach != nil {
		streams = append(streams, grpc.StreamDesc{StreamName: "AttachCommand", ServerStreams: true, Handler: server.attach})
	}
	rpc.RegisterService(&grpc.ServiceDesc{
		ServiceName: "databricks.sandbox.SandboxService", HandlerType: (*any)(nil),
		Streams: streams,
		Methods: []grpc.MethodDesc{{MethodName: "TerminateCommand", Handler: server.terminate}},
	}, server)
	t.Cleanup(rpc.Stop)
	endpoint := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.Header.Get("Content-Type"), "application/grpc") {
			rpc.ServeHTTP(w, r)
			return
		}
		server.serveREST(w, r)
	}))
	endpoint.EnableHTTP2 = true
	endpoint.StartTLS()
	t.Cleanup(endpoint.Close)
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: endpoint.URL, Token: "test-token", WorkspaceID: "123", InsecureSkipVerify: true, HTTPTransport: endpoint.Client().Transport})
	require.NoError(t, err)
	return w
}

// testCommandDependencies resolves every sandbox to sandboxes/test.
var testCommandDependencies = CommandDependencies{ResolveName: func(context.Context, *databricks.WorkspaceClient, string) (string, error) {
	return "sandboxes/test", nil
}}

func skipAuthentication(*cobra.Command, []string) error { return nil }

// runExecCommand runs `exec` with args and returns its stdout, stderr and error.
func runExecCommand(t *testing.T, w *databricks.WorkspaceClient, args ...string) (string, string, error) {
	t.Helper()
	return runExecCommandContext(t.Context(), w, args...)
}

func runExecCommandContext(ctx context.Context, w *databricks.WorkspaceClient, args ...string) (string, string, error) {
	return runTestCommandContext(ctx, w, newExecCommand(testCommandDependencies, skipAuthentication), args...)
}

func runTestCommand(t *testing.T, w *databricks.WorkspaceClient, cmd *cobra.Command, args ...string) (string, string, error) {
	t.Helper()
	return runTestCommandContext(t.Context(), w, cmd, args...)
}

func runTestCommandContext(ctx context.Context, w *databricks.WorkspaceClient, cmd *cobra.Command, args ...string) (string, string, error) {
	// The root command silences these in the CLI and prints the error itself.
	cmd.SilenceUsage, cmd.SilenceErrors = true, true
	output := flags.OutputText
	cmd.Flags().VarP(&output, "output", "o", "output type")
	var stdout, stderr bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs(args)
	err := cmd.ExecuteContext(cmdctx.SetWorkspaceClient(ctx, w))
	return stdout.String(), stderr.String(), err
}

func dataEvent(stream, text string) *sandboxexec.ProcessEvent {
	data := &sandboxexec.DataEvent{Output: &sandboxexec.DataEvent_Stdout{Stdout: []byte(text)}}
	if stream == "stderr" {
		data = &sandboxexec.DataEvent{Output: &sandboxexec.DataEvent_Stderr{Stderr: []byte(text)}}
	}
	return &sandboxexec.ProcessEvent{Event: &sandboxexec.ProcessEvent_Data{Data: data}}
}

func endEvent(code int32) *sandboxexec.ProcessEvent {
	return &sandboxexec.ProcessEvent{Event: &sandboxexec.ProcessEvent_End{End: &sandboxexec.EndEvent{ExitCode: new(code)}}}
}

func TestExecStreamsOutputAndExitsWithRemoteStatus(t *testing.T) {
	server := &execTestServer{events: []*sandboxexec.ProcessEvent{dataEvent("stdout", "out\n"), dataEvent("stderr", "err\n"), endEvent(3)}}
	w := newExecTestWorkspace(t, server)
	stdout, stderr, err := runExecCommand(t, w, "test", "--env", "A=1", "--env", "B=x=y", "--", "/bin/sh", "-c", "exit 3")
	assert.Equal(t, 3, root.ExitStatus(err))
	assert.ErrorIs(t, err, root.ErrAlreadyPrinted)
	assert.Equal(t, "out\n", stdout)
	assert.Equal(t, "err\n", stderr)
	require.Len(t, server.requests, 1)
	request := server.requests[0]
	assert.Equal(t, "/bin/sh", request.GetCmd())
	assert.Equal(t, []string{"-c", "exit 3"}, request.GetArgs())
	assert.Equal(t, map[string]string{"A": "1", "B": "x=y"}, request.GetEnvs())
	assert.Empty(t, server.terminated)
}

func TestExecSucceedsOnZeroExit(t *testing.T) {
	server := &execTestServer{events: []*sandboxexec.ProcessEvent{endEvent(0)}}
	_, _, err := runExecCommand(t, newExecTestWorkspace(t, server), "--", "true")
	assert.NoError(t, err)
}

func TestExecJSONCapturesOutput(t *testing.T) {
	server := &execTestServer{events: []*sandboxexec.ProcessEvent{dataEvent("stdout", "hello\n"), dataEvent("stderr", "warn\n"), endEvent(0)}}
	stdout, _, err := runExecCommand(t, newExecTestWorkspace(t, server), "-o", "json", "--", "echo", "hello")
	require.NoError(t, err)
	var result execResult
	require.NoError(t, json.Unmarshal([]byte(stdout), &result))
	assert.Equal(t, server.requests[0].GetCommandId(), result.CommandID)
	assert.Equal(t, "EXECUTE_COMMAND_STATUS_COMPLETED", result.Status)
	require.NotNil(t, result.ExitCode)
	assert.Equal(t, 0, *result.ExitCode)
	assert.Equal(t, "hello\n", result.Stdout)
	assert.Equal(t, "warn\n", result.Stderr)
}

func TestExecDetachPrintsCommandIDAndLeavesCommandRunning(t *testing.T) {
	// The stream stays open with no end event, so returning proves detach stopped at the start event.
	server := &execTestServer{events: []*sandboxexec.ProcessEvent{dataEvent("stdout", "ignored")}, sent: func() {}}
	stdout, _, err := runExecCommand(t, newExecTestWorkspace(t, server), "--detach", "--", "sleep", "infinity")
	require.NoError(t, err)
	assert.Equal(t, server.requests[0].GetCommandId()+"\n", stdout)
	assert.Empty(t, server.terminated)
}

func TestExecDetachFailsWhenCommandEndsBeforeStart(t *testing.T) {
	server := &execTestServer{
		skipStart: true,
		events: []*sandboxexec.ProcessEvent{
			dataEvent("stderr", "Failed to spawn: No such file or directory (os error 2)"),
			{Event: &sandboxexec.ProcessEvent_End{End: &sandboxexec.EndEvent{}}},
		},
	}
	stdout, stderr, err := runExecCommand(t, newExecTestWorkspace(t, server), "--detach", "--", "/no/such/binary")
	assert.Equal(t, execCLIErrorStatus, root.ExitStatus(err))
	assert.EqualError(t, err, "command "+server.requests[0].GetCommandId()+" did not start")
	assert.Empty(t, stdout)
	assert.Equal(t, "Failed to spawn: No such file or directory (os error 2)", stderr)
	assert.Empty(t, server.terminated)
}

func TestExecInterruptBeforeStartExitsWithCLIStatus(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	server := &execTestServer{}
	_, _, err := runExecCommandContext(ctx, newExecTestWorkspace(t, server), "--sync", "--", "ls")
	assert.Equal(t, execCLIErrorStatus, root.ExitStatus(err))
	assert.EqualError(t, err, "interrupted before the command started")
	assert.Empty(t, server.syncBodies)
}

func TestExecSyncReportsTruncatedOutput(t *testing.T) {
	response := `{"command_id":"c1","status":"EXECUTE_COMMAND_STATUS_COMPLETED","stdout":"head","truncated":true}`
	t.Run("text", func(t *testing.T) {
		stdout, stderr, err := runExecCommand(t, newExecTestWorkspace(t, &execTestServer{syncResponse: response}), "--sync", "--", "cat", "big.log")
		require.NoError(t, err)
		assert.Equal(t, "head", stdout)
		assert.Contains(t, stderr, "was truncated")
	})
	t.Run("json", func(t *testing.T) {
		stdout, _, err := runExecCommand(t, newExecTestWorkspace(t, &execTestServer{syncResponse: response}), "--sync", "-o", "json", "--", "cat", "big.log")
		require.NoError(t, err)
		var result execResult
		require.NoError(t, json.Unmarshal([]byte(stdout), &result))
		assert.True(t, result.Truncated)
	})
}

func TestExecTerminatesCommandWhenOutputIsLost(t *testing.T) {
	server := &execTestServer{streamErr: status.Error(codes.InvalidArgument, "output gone")}
	_, _, err := runExecCommand(t, newExecTestWorkspace(t, server), "--", "sleep", "60")
	assert.Equal(t, execCLIErrorStatus, root.ExitStatus(err))
	assert.ErrorContains(t, err, "output gone")
	assert.Equal(t, []string{server.requests[0].GetCommandId()}, server.terminated)
}

func TestExecFailsWhenCommandEndsWithoutExitCode(t *testing.T) {
	// The daemon reports a command it could not spawn this way.
	spawnFailed := []*sandboxexec.ProcessEvent{
		dataEvent("stderr", "Failed to spawn: No such file or directory (os error 2)"),
		{Event: &sandboxexec.ProcessEvent_End{End: &sandboxexec.EndEvent{}}},
	}
	t.Run("text", func(t *testing.T) {
		server := &execTestServer{events: spawnFailed}
		_, stderr, err := runExecCommand(t, newExecTestWorkspace(t, server), "--", "/no/such/binary")
		assert.Equal(t, execCLIErrorStatus, root.ExitStatus(err))
		assert.EqualError(t, err, "command "+server.requests[0].GetCommandId()+" did not complete")
		assert.Equal(t, "Failed to spawn: No such file or directory (os error 2)", stderr)
		assert.Empty(t, server.terminated)
	})
	t.Run("json", func(t *testing.T) {
		server := &execTestServer{events: spawnFailed}
		stdout, _, err := runExecCommand(t, newExecTestWorkspace(t, server), "-o", "json", "--", "/no/such/binary")
		assert.Equal(t, execCLIErrorStatus, root.ExitStatus(err))
		var result execResult
		require.NoError(t, json.Unmarshal([]byte(stdout), &result))
		assert.Equal(t, "EXECUTE_COMMAND_STATUS_FAILED", result.Status)
		assert.Nil(t, result.ExitCode)
	})
}

func TestExecInterruptStopsCommand(t *testing.T) {
	// Canceling the context takes the same path as Ctrl-C.
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	server := &execTestServer{events: []*sandboxexec.ProcessEvent{dataEvent("stdout", "started\n")}, sent: cancel}
	_, _, err := runExecCommandContext(ctx, newExecTestWorkspace(t, server), "--", "sleep", "60")
	commandID := server.requests[0].GetCommandId()
	assert.Equal(t, execCLIErrorStatus, root.ExitStatus(err))
	assert.EqualError(t, err, "interrupted command "+commandID)
	assert.Equal(t, []string{commandID}, server.terminated)
}

func TestExecSync(t *testing.T) {
	for _, test := range []struct {
		name       string
		response   string
		args       []string
		wantStatus int
		wantStdout string
		wantError  string
	}{
		{
			name:       "completed with nonzero exit",
			response:   `{"command_id":"c1","status":"EXECUTE_COMMAND_STATUS_COMPLETED","exit_code":2,"stdout":"listing\n"}`,
			wantStatus: 2,
			wantStdout: "listing\n",
		},
		{
			name:       "timed out",
			response:   `{"command_id":"c1","status":"EXECUTE_COMMAND_STATUS_TIMED_OUT","stdout":"partial"}`,
			wantStatus: execCLIErrorStatus,
			wantStdout: "partial",
			wantError:  "command c1 timed out",
		},
		{
			name:       "json omits the exit code when the command did not complete",
			response:   `{"command_id":"c1","status":"EXECUTE_COMMAND_STATUS_FAILED"}`,
			args:       []string{"-o", "json"},
			wantStatus: execCLIErrorStatus,
			wantStdout: "{\n  \"command_id\": \"c1\",\n  \"status\": \"EXECUTE_COMMAND_STATUS_FAILED\"\n}\n",
			wantError:  "did not complete",
		},
		{
			name:       "failed to start without a command ID",
			response:   `{"status":"EXECUTE_COMMAND_STATUS_FAILED","stderr":"Failed to spawn"}`,
			wantStatus: execCLIErrorStatus,
			wantError:  "command did not complete: EXECUTE_COMMAND_STATUS_FAILED",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := &execTestServer{syncResponse: test.response}
			args := append([]string{"--sync", "--timeout", "30s", "--env", "A=1"}, test.args...)
			stdout, _, err := runExecCommand(t, newExecTestWorkspace(t, server), append(args, "--", "ls", "/tmp")...)
			assert.Equal(t, test.wantStatus, root.ExitStatus(err))
			assert.Equal(t, test.wantStdout, stdout)
			if test.wantError != "" {
				assert.ErrorContains(t, err, test.wantError)
			}
			require.Len(t, server.syncBodies, 1)
			assert.Equal(t, map[string]any{"cmd": "ls", "args": []any{"/tmp"}, "envs": map[string]any{"A": "1"}, "execution_timeout": "30s"}, server.syncBodies[0])
			assert.Empty(t, server.requests)
		})
	}
}

func TestExecRejectsInvalidUsageWithCLIStatus(t *testing.T) {
	for _, test := range []struct {
		name      string
		args      []string
		wantError string
	}{
		// The acceptance test covers a missing separator, --timeout without --sync,
		// --sync with --detach, a malformed --env, and an unknown flag.
		{
			name:      "two sandboxes",
			args:      []string{"a", "b", "--", "ls"},
			wantError: "at most one sandbox",
		},
		{
			name:      "missing command",
			args:      []string{"--"},
			wantError: "specify a command after --",
		},
		{
			name:      "empty env key",
			args:      []string{"--env", "=1", "--", "ls"},
			wantError: "KEY=VALUE",
		},
		{
			name:      "nonpositive timeout",
			args:      []string{"--sync", "--timeout", "0s", "--", "ls"},
			wantError: "--timeout must be positive",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := &execTestServer{}
			_, _, err := runExecCommand(t, newExecTestWorkspace(t, server), test.args...)
			assert.Equal(t, execCLIErrorStatus, root.ExitStatus(err))
			assert.ErrorContains(t, err, test.wantError)
			assert.NotErrorIs(t, err, root.ErrAlreadyPrinted)
			assert.Empty(t, server.requests)
			assert.Empty(t, server.syncBodies)
		})
	}
}
