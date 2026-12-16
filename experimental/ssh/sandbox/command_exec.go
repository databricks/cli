package sandbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
	"uuid"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/experimental/ssh/sandbox/internal/sandboxexec"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/common/types/duration"
	sdk "github.com/databricks/databricks-sdk-go/service/sandbox"
	"github.com/spf13/cobra"
)

// execCLIErrorStatus is the exit status for failures of the CLI itself, as
// opposed to the remote command's own exit status. It matches OpenSSH.
const execCLIErrorStatus = 255

// execOutputLifetime renews a command-output stream, here and for the SSH
// server, before the gateway route's one-hour limit.
const execOutputLifetime = 25 * time.Minute

// errEndedBeforeStart reports, with detach, a command that ended before it started.
var errEndedBeforeStart = errors.New("command ended before it started")

type execOptions struct {
	command sandboxexec.Command
	sync    bool
	detach  bool
	timeout time.Duration
	json    bool
}

// execResult is the JSON form of a command execution.
type execResult struct {
	CommandID string `json:"command_id"`
	Status    string `json:"status,omitempty"`
	ExitCode  *int   `json:"exit_code,omitempty"`
	Stdout    string `json:"stdout,omitempty"`
	Stderr    string `json:"stderr,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
}

// NewExecCommand runs a command in a sandbox through the public command-execution API.
func NewExecCommand(deps CommandDependencies) *cobra.Command {
	return newExecCommand(deps, root.MustWorkspaceClient)
}

// newExecCommand validates arguments before authenticate, so tests can supply
// the workspace client while still exercising validation.
func newExecCommand(deps CommandDependencies, authenticate func(*cobra.Command, []string) error) *cobra.Command {
	var envs []string
	var requested string
	var options execOptions
	cmd := &cobra.Command{
		Use:   "exec [sandbox-id] [flags] -- <command> [args...]",
		Short: "Run a command in a Sandbox environment",
		Long: `Run a command in your default or a named sandbox and wait for it to exit.

The command runs without a shell; use "-- /bin/sh -c '...'" for shell syntax.
Its output is streamed as it is written. A stopped sandbox is started first.
Standard input is not forwarded.

The CLI exits with the command's exit status. Failures of the CLI itself,
including an interrupt and a command that times out or fails to start, exit
with status 255. Interrupting a streaming command stops it in the sandbox.

With --sync the command runs through the unary API and its output, up to
512 KiB per stream, is returned when it exits; --timeout bounds how long it may
run. Interrupting --sync leaves the command running. With --detach the CLI
prints the command ID once the command starts and leaves it running, so it
does not report a failure after the start.

With -o json the CLI prints one object with the command ID, status, exit code
and captured output instead of streaming.

Examples:
  databricks sandbox exec -- uname -a
  databricks sandbox exec happy-panda-1234 -- /bin/sh -c 'echo $HOME'
  databricks sandbox exec happy-panda-1234 --env DEBUG=1 -- python3 train.py
  databricks sandbox exec happy-panda-1234 --sync --timeout 30s -- ls /tmp
  databricks sandbox exec happy-panda-1234 --detach -- python3 -m http.server 10080`,
		Args:              cobra.ArbitraryArgs,
		ValidArgsFunction: deps.Complete,
		PreRunE: func(cmd *cobra.Command, args []string) error {
			var err error
			if requested, err = parseExecArgs(cmd, args, &options); err != nil {
				return execCLIError(err)
			}
			if options.command.Envs, err = parseExecEnvs(envs); err != nil {
				return execCLIError(err)
			}
			if err := validateExecOptions(cmd, options); err != nil {
				return execCLIError(err)
			}
			options.json = root.OutputType(cmd) == flags.OutputJSON
			return execCLIError(authenticate(cmd, args))
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			return runExec(cmd, deps, requested, options)
		},
	}
	cmd.SetFlagErrorFunc(execFlagError)
	cmd.Flags().StringArrayVar(&envs, "env", nil, "Set an environment variable as KEY=VALUE (repeatable)")
	cmd.Flags().BoolVar(&options.sync, "sync", false, "Run through the unary API and return the output when the command exits")
	cmd.Flags().DurationVar(&options.timeout, "timeout", 0, "Maximum time the command may run; requires --sync")
	cmd.Flags().BoolVar(&options.detach, "detach", false, "Print the command ID once the command starts and leave it running")
	return cmd
}

func parseExecArgs(cmd *cobra.Command, args []string, options *execOptions) (string, error) {
	dash := cmd.ArgsLenAtDash()
	if dash == -1 {
		return "", errors.New("separate the command from the sandbox with --, for example: databricks sandbox exec -- uname -a")
	}
	if dash > 1 {
		return "", errors.New("specify at most one sandbox before --")
	}
	if dash == len(args) {
		return "", errors.New("specify a command after --")
	}
	options.command.Executable = args[dash]
	options.command.Args = args[dash+1:]
	if dash == 1 {
		return args[0], nil
	}
	return "", nil
}

func parseExecEnvs(envs []string) (map[string]string, error) {
	if len(envs) == 0 {
		return nil, nil
	}
	result := make(map[string]string, len(envs))
	for _, env := range envs {
		key, value, ok := strings.Cut(env, "=")
		if !ok || key == "" {
			return nil, fmt.Errorf("--env %q must have the form KEY=VALUE", env)
		}
		result[key] = value
	}
	return result, nil
}

func validateExecOptions(cmd *cobra.Command, options execOptions) error {
	if cmd.Flags().Changed("timeout") {
		if !options.sync {
			return errors.New("--timeout requires --sync")
		}
		if options.timeout <= 0 {
			return errors.New("--timeout must be positive")
		}
	}
	if options.sync && options.detach {
		return errors.New("--sync and --detach cannot be used together")
	}
	return nil
}

func runExec(cmd *cobra.Command, deps CommandDependencies, requested string, options execOptions) error {
	// Catch interrupts for the whole command so they exit 255, not by the signal.
	ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	w := cmdctx.WorkspaceClient(ctx)
	name, err := deps.ResolveName(ctx, w, requested)
	if err != nil {
		return execCLIError(interrupted(ctx, err, "interrupted before the command started"))
	}
	// The gateway starts a stopped sandbox too, but the unary route's budget
	// is shorter than a cold start.
	if err := WaitForRunning(ctx, w, name); err != nil {
		return execCLIError(interrupted(ctx, err, "interrupted before the command started"))
	}
	if options.sync {
		return execSync(ctx, w, name, options, cmd.OutOrStdout(), cmd.ErrOrStderr())
	}
	return execStream(ctx, w, name, options, cmd.OutOrStdout(), cmd.ErrOrStderr())
}

func execSync(ctx context.Context, w *databricks.WorkspaceClient, name string, options execOptions, stdout, stderr io.Writer) error {
	request := sdk.ExecuteCommandSyncRequest{
		Name: name,
		Cmd:  options.command.Executable,
		Args: options.command.Args,
		Envs: options.command.Envs,
	}
	if options.timeout > 0 {
		request.ExecutionTimeout = duration.New(options.timeout)
	}
	response, err := w.Sandbox.ExecuteCommandSync(ctx, request)
	if err != nil {
		// The unary API returns no command ID until the command exits, so the CLI can't stop it.
		return execCLIError(interrupted(ctx, err, "interrupted; the command may still be running in the sandbox"))
	}
	if err := writeSyncResult(response, options.json, stdout, stderr); err != nil {
		return execCLIError(err)
	}
	switch response.Status {
	case sdk.ExecuteCommandStatusExecuteCommandStatusCompleted:
		return remoteExitStatus(response.ExitCode)
	case sdk.ExecuteCommandStatusExecuteCommandStatusTimedOut:
		return execCLIError(fmt.Errorf("%s timed out", describeCommand(response.CommandId)))
	default:
		return execCLIError(fmt.Errorf("%s did not complete: %s", describeCommand(response.CommandId), response.Status))
	}
}

// writeSyncResult prints a unary result. Truncated output keeps the command's
// own exit status, so it is flagged in JSON and warned about on stderr.
func writeSyncResult(response *sdk.ExecuteCommandSyncResponse, asJSON bool, stdout, stderr io.Writer) error {
	if asJSON {
		result := execResult{CommandID: response.CommandId, Status: string(response.Status), Stdout: response.Stdout, Stderr: response.Stderr, Truncated: response.Truncated}
		if response.Status == sdk.ExecuteCommandStatusExecuteCommandStatusCompleted {
			result.ExitCode = &response.ExitCode
		}
		return writeExecJSON(stdout, result)
	}
	if _, err := io.WriteString(stdout, response.Stdout); err != nil {
		return err
	}
	if _, err := io.WriteString(stderr, response.Stderr); err != nil {
		return err
	}
	if response.Truncated {
		_, err := fmt.Fprintln(stderr, "Warning: the command's output exceeded the 512 KiB limit of --sync and was truncated; run it without --sync for the full output")
		return err
	}
	return nil
}

// interrupted replaces an error caused by an interrupt, whose text only says
// that the context was canceled.
func interrupted(ctx context.Context, err error, message string) error {
	if ctx.Err() != nil {
		return errors.New(message)
	}
	return err
}

// describeCommand names a command in errors. The unary API returns no command
// ID for a command that failed to start.
func describeCommand(commandID string) string {
	if commandID == "" {
		return "command"
	}
	return "command " + commandID
}

func execStream(ctx context.Context, w *databricks.WorkspaceClient, name string, options execOptions, stdout, stderr io.Writer) error {
	client, err := sandboxexec.New(w, name)
	if err != nil {
		return execCLIError(err)
	}
	defer client.Close()
	commandID := uuid.New().String()
	output, err := client.Follow(ctx, commandID, options.command, execOutputLifetime)
	if err != nil {
		return execCLIError(interrupted(ctx, fmt.Errorf("start command: %w", err), "interrupted before the command started"))
	}
	if options.detach {
		// Output before the start event is a spawn diagnostic; JSON keeps stdout for the result.
		if _, err := followCommand(output, true, io.Discard, stderr); err != nil {
			if errors.Is(err, errEndedBeforeStart) {
				return execCLIError(fmt.Errorf("command %s did not start", commandID))
			}
			terminateCommand(ctx, client, commandID)
			return execCLIError(interrupted(ctx, err, "interrupted command "+commandID))
		}
		if options.json {
			return execCLIError(writeExecJSON(stdout, execResult{CommandID: commandID}))
		}
		_, err := fmt.Fprintln(stdout, commandID)
		return execCLIError(err)
	}
	exitCode, err := copyCommandOutput(output, commandID, options.json, stdout, stderr)
	if err == nil && exitCode == nil {
		// The command failed to start or was killed by a signal; a spawn
		// failure's diagnostic is already on stderr.
		return execCLIError(fmt.Errorf("command %s did not complete", commandID))
	}
	if err != nil {
		// An interrupt or a lost output stream must not leave the command running.
		terminateCommand(ctx, client, commandID)
		return execCLIError(interrupted(ctx, err, "interrupted command "+commandID))
	}
	return remoteExitStatus(*exitCode)
}

// copyCommandOutput follows output until the command exits and returns its exit
// status, or nil if the command ended without one. It writes the output to
// stdout and stderr as it arrives or, with asJSON, prints one execResult to
// stdout once the command exits.
func copyCommandOutput(output commandOutput, commandID string, asJSON bool, stdout, stderr io.Writer) (*int, error) {
	if !asJSON {
		return followCommand(output, false, stdout, stderr)
	}
	var capturedStdout, capturedStderr strings.Builder
	exitCode, err := followCommand(output, false, &capturedStdout, &capturedStderr)
	if err != nil {
		return nil, err
	}
	result := execResult{
		CommandID: commandID,
		Status:    string(sdk.ExecuteCommandStatusExecuteCommandStatusCompleted),
		ExitCode:  exitCode,
		Stdout:    capturedStdout.String(),
		Stderr:    capturedStderr.String(),
	}
	if exitCode == nil {
		result.Status = string(sdk.ExecuteCommandStatusExecuteCommandStatusFailed)
	}
	return exitCode, writeExecJSON(stdout, result)
}

type commandOutput interface {
	Recv() (*sandboxexec.ExecuteCommandResponse, error)
}

// followCommand copies the command's output until it exits and returns its exit
// status. With detach it returns once the command has started.
func followCommand(output commandOutput, detach bool, stdout, stderr io.Writer) (*int, error) {
	for {
		response, err := output.Recv()
		if errors.Is(err, io.EOF) {
			return nil, errors.New("command output ended before the command exited")
		}
		if err != nil {
			return nil, fmt.Errorf("read command output: %w", err)
		}
		switch event := response.GetProcessEvent().GetEvent().(type) {
		case *sandboxexec.ProcessEvent_Start:
			if detach {
				return nil, nil
			}
		case *sandboxexec.ProcessEvent_Data:
			if err := writeCommandData(event.Data, stdout, stderr); err != nil {
				return nil, err
			}
		case *sandboxexec.ProcessEvent_End:
			if detach {
				return nil, errEndedBeforeStart
			}
			// The daemon omits the exit code for a command that failed to start
			// or was killed by a signal.
			if event.End.ExitCode == nil {
				return nil, nil
			}
			return new(int(event.End.GetExitCode())), nil
		}
	}
}

func writeCommandData(data *sandboxexec.DataEvent, stdout, stderr io.Writer) error {
	var err error
	switch output := data.GetOutput().(type) {
	case *sandboxexec.DataEvent_Stdout:
		_, err = stdout.Write(output.Stdout)
	case *sandboxexec.DataEvent_Stderr:
		_, err = stderr.Write(output.Stderr)
	case *sandboxexec.DataEvent_Pty:
		_, err = stdout.Write(output.Pty)
	}
	return err
}

func terminateCommand(ctx context.Context, client *sandboxexec.Client, commandID string) {
	if err := stopCommand(ctx, client, commandID); err != nil {
		log.Warnf(ctx, "Could not stop command %s in the sandbox: %v", commandID, err)
	}
}

// stopCommand terminates a command with a bounded timeout that outlives an
// interrupted ctx.
func stopCommand(ctx context.Context, client *sandboxexec.Client, commandID string) error {
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	return client.Terminate(cleanupCtx, commandID)
}

func writeExecJSON(w io.Writer, result execResult) error {
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	return encoder.Encode(result)
}

// remoteExitStatus exits with the command's status without printing an error:
// the command already wrote its own diagnostics.
func remoteExitStatus(code int) error {
	if code == 0 {
		return nil
	}
	return errors.Join(root.ErrAlreadyPrinted, &root.ExitStatusError{Status: code, Err: fmt.Errorf("command exited with status %d", code)})
}

// execFlagError keeps the parent's flag error, with its suggestion and usage
// text, and only changes the exit status.
func execFlagError(c *cobra.Command, err error) error {
	if c.HasParent() {
		err = c.Parent().FlagErrorFunc()(c, err)
	}
	return execCLIError(err)
}

func execCLIError(err error) error {
	if err == nil {
		return nil
	}
	return &root.ExitStatusError{Status: execCLIErrorStatus, Err: err}
}
