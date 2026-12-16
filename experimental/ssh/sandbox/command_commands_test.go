package sandbox

import (
	"encoding/json"
	"io"
	"net/http"
	"sync"
	"testing"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/experimental/ssh/sandbox/internal/sandboxexec"
	sdk "github.com/databricks/databricks-sdk-go/service/sandbox"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// listCommandsServer serves ListCommands pages keyed by the page token they answer.
func listCommandsServer(t *testing.T, pages map[string]string) (*execTestServer, *[]string) {
	t.Helper()
	var mu sync.Mutex
	var tokens []string
	server := &execTestServer{rest: func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/2.0/sandbox-exec/sandboxes/test/commands" {
			_, _ = io.WriteString(w, `{}`)
			return
		}
		token := r.URL.Query().Get("page_token")
		mu.Lock()
		tokens = append(tokens, token)
		mu.Unlock()
		_, _ = io.WriteString(w, pages[token])
	}}
	return server, &tokens
}

func runCommandsList(t *testing.T, server *execTestServer, args ...string) (string, error) {
	t.Helper()
	stdout, _, err := runTestCommand(t, newExecTestWorkspace(t, server), newCommandsListCommand(testCommandDependencies, skipAuthentication), args...)
	return stdout, err
}

func TestCommandsListFollowsPagesAndPrintsTable(t *testing.T) {
	server, tokens := listCommandsServer(t, map[string]string{
		"":      `{"commands":[{"command_id":"c2","cmd":"sleep","args":["60"],"pid":7}],"next_page_token":"next"}`,
		"next":  `{"commands":[{"command_id":"c1","cmd":"/bin/sh","args":["-c","exit 3"],"finished":true,"exit_code":3}]}`,
		"other": `{}`,
	})
	stdout, err := runCommandsList(t, server)
	require.NoError(t, err)
	assert.Equal(t, []string{"", "next"}, *tokens)
	assert.Equal(t, ""+
		"COMMAND ID  STATUS    EXIT CODE  COMMAND\n"+
		"c2          running              sleep 60\n"+
		"c1          finished  3          /bin/sh -c \"exit 3\"\n", stdout)
}

func TestCommandsListQuotesArgumentsThatWouldBreakTheRow(t *testing.T) {
	server, _ := listCommandsServer(t, map[string]string{
		"": `{"commands":[{"command_id":"c1","cmd":"printf","args":["a\tb\n",""],"finished":true,"exit_code":0}]}`,
	})
	stdout, err := runCommandsList(t, server)
	require.NoError(t, err)
	assert.Equal(t, ""+
		"COMMAND ID  STATUS    EXIT CODE  COMMAND\n"+
		"c1          finished  0          printf \"a\\tb\\n\" \"\"\n", stdout)
}

func TestCommandsListShowsMissingExitCode(t *testing.T) {
	// The API omits exit_code for a command that failed to start; an explicit 0 is a real exit status.
	server, _ := listCommandsServer(t, map[string]string{
		"": `{"commands":[{"command_id":"c2","cmd":"/no/such/binary","finished":true},{"command_id":"c1","cmd":"true","finished":true,"exit_code":0}]}`,
	})
	stdout, err := runCommandsList(t, server)
	require.NoError(t, err)
	assert.Equal(t, ""+
		"COMMAND ID  STATUS    EXIT CODE  COMMAND\n"+
		"c2          finished  -          /no/such/binary\n"+
		"c1          finished  0          true\n", stdout)
}

func TestCommandsListJSON(t *testing.T) {
	server, _ := listCommandsServer(t, map[string]string{
		"": `{"commands":[{"command_id":"c1","cmd":"true","finished":true}]}`,
	})
	stdout, err := runCommandsList(t, server, "-o", "json")
	require.NoError(t, err)
	var commands []sdk.Command
	require.NoError(t, json.Unmarshal([]byte(stdout), &commands))
	require.Len(t, commands, 1)
	assert.Equal(t, "c1", commands[0].CommandId)
	assert.Equal(t, "true", commands[0].Cmd)
	assert.True(t, commands[0].Finished)
}

func TestCommandsListEmptyJSONIsAnArray(t *testing.T) {
	server, _ := listCommandsServer(t, map[string]string{"": `{}`})
	stdout, err := runCommandsList(t, server, "-o", "json")
	require.NoError(t, err)
	assert.Equal(t, "[]\n", stdout)
}

func TestCommandsListRejectsRepeatedPageToken(t *testing.T) {
	server, _ := listCommandsServer(t, map[string]string{"": `{"next_page_token":"loop"}`, "loop": `{"next_page_token":"loop"}`})
	_, err := runCommandsList(t, server)
	assert.ErrorContains(t, err, `repeated page token "loop"`)
}

// attachServer replays events for command c1 and records each attach request.
func attachServer(t *testing.T, events []*sandboxexec.ProcessEvent, attachErr error) (*execTestServer, *[]*sandboxexec.AttachCommandRequest) {
	t.Helper()
	var mu sync.Mutex
	var requests []*sandboxexec.AttachCommandRequest
	server := &execTestServer{attach: func(_ any, stream grpc.ServerStream) error {
		request := new(sandboxexec.AttachCommandRequest)
		if err := stream.RecvMsg(request); err != nil {
			return err
		}
		mu.Lock()
		requests = append(requests, request)
		mu.Unlock()
		if attachErr != nil {
			return attachErr
		}
		for i, event := range events {
			if err := stream.SendMsg(&sandboxexec.ExecuteCommandResponse{ProcessEvent: event, SequenceNumber: new(int64(i + 1))}); err != nil {
				return err
			}
		}
		return nil
	}}
	return server, &requests
}

func runCommandsAttach(t *testing.T, server *execTestServer, args ...string) (string, string, error) {
	t.Helper()
	return runTestCommand(t, newExecTestWorkspace(t, server), newCommandsAttachCommand(testCommandDependencies, skipAuthentication), args...)
}

func TestCommandsAttachReplaysOutputAndExitsWithRemoteStatus(t *testing.T) {
	start := &sandboxexec.ProcessEvent{Event: &sandboxexec.ProcessEvent_Start{Start: &sandboxexec.StartEvent{CommandId: new("c1")}}}
	server, requests := attachServer(t, []*sandboxexec.ProcessEvent{start, dataEvent("stdout", "out\n"), dataEvent("stderr", "err\n"), endEvent(4)}, nil)
	stdout, stderr, err := runCommandsAttach(t, server, "c1")
	assert.Equal(t, 4, root.ExitStatus(err))
	assert.ErrorIs(t, err, root.ErrAlreadyPrinted)
	assert.Equal(t, "out\n", stdout)
	assert.Equal(t, "err\n", stderr)
	require.Len(t, *requests, 1)
	assert.Equal(t, "c1", (*requests)[0].GetCommandId())
	assert.Zero(t, (*requests)[0].GetLastSequenceNumber())
	assert.Empty(t, server.requests, "attach must not start a command")
	assert.Empty(t, server.terminated)
}

func TestCommandsAttachJSON(t *testing.T) {
	server, _ := attachServer(t, []*sandboxexec.ProcessEvent{dataEvent("stdout", "done\n"), endEvent(0)}, nil)
	stdout, _, err := runCommandsAttach(t, server, "sandbox", "c1", "-o", "json")
	require.NoError(t, err)
	var result execResult
	require.NoError(t, json.Unmarshal([]byte(stdout), &result))
	assert.Equal(t, "c1", result.CommandID)
	require.NotNil(t, result.ExitCode)
	assert.Equal(t, 0, *result.ExitCode)
	assert.Equal(t, "done\n", result.Stdout)
}

func TestCommandsAttachFailsWhenCommandEndedWithoutExitCode(t *testing.T) {
	// The daemon reports a command it could not spawn this way.
	server, _ := attachServer(t, []*sandboxexec.ProcessEvent{{Event: &sandboxexec.ProcessEvent_End{End: &sandboxexec.EndEvent{}}}}, nil)
	_, _, err := runCommandsAttach(t, server, "c1")
	assert.Equal(t, execCLIErrorStatus, root.ExitStatus(err))
	assert.EqualError(t, err, "command c1 did not complete")
}

func TestCommandsAttachFailureExitsWithCLIStatusAndLeavesCommandRunning(t *testing.T) {
	server, _ := attachServer(t, nil, status.Error(codes.NotFound, "command not found"))
	_, _, err := runCommandsAttach(t, server, "c1")
	assert.Equal(t, execCLIErrorStatus, root.ExitStatus(err))
	assert.ErrorContains(t, err, "command not found")
	assert.Empty(t, server.terminated)
}

func TestCommandsAttachFailsEarlyOnStoppedSandbox(t *testing.T) {
	server, requests := attachServer(t, nil, nil)
	server.sandboxState = "SANDBOX_STATE_STOPPED"
	_, _, err := runCommandsAttach(t, server, "c1")
	assert.Equal(t, execCLIErrorStatus, root.ExitStatus(err))
	assert.EqualError(t, err, "sandbox sandboxes/test is stopped, so it has no command c1 to follow")
	assert.Empty(t, *requests)
}

func TestCommandsAttachRejectsTooManyArgumentsWithCLIStatus(t *testing.T) {
	// The acceptance test covers a missing command ID.
	_, _, err := runCommandsAttach(t, &execTestServer{}, "a", "b", "c")
	assert.Equal(t, execCLIErrorStatus, root.ExitStatus(err))
}
