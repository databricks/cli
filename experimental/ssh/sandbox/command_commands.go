package sandbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"text/tabwriter"
	"unicode"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/experimental/ssh/sandbox/internal/sandboxexec"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/databricks-sdk-go"
	sdk "github.com/databricks/databricks-sdk-go/service/sandbox"
	"github.com/spf13/cobra"
)

const listCommandsPageSize = 100

// NewCommandsCommand groups the commands that inspect command executions in a sandbox.
func NewCommandsCommand(deps CommandDependencies) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "commands",
		Short: "Inspect commands run in a Sandbox environment",
		Long: `Inspect commands run in a Sandbox environment, such as those started
with databricks sandbox exec.`,
		Args: cobra.NoArgs,
		RunE: root.ReportUnknownSubcommand,
	}
	cmd.AddCommand(
		newCommandsListCommand(deps, root.MustWorkspaceClient),
		newCommandsAttachCommand(deps, root.MustWorkspaceClient),
	)
	return cmd
}

func newCommandsListCommand(deps CommandDependencies, authenticate func(*cobra.Command, []string) error) *cobra.Command {
	return &cobra.Command{
		Use:   "list [sandbox-id]",
		Short: "List the commands in a Sandbox environment",
		Long: `List the running and finished commands in your default or a named sandbox,
newest first. The sandbox keeps finished commands only for a short time.

Examples:
  databricks sandbox commands list
  databricks sandbox commands list happy-panda-1234 -o json`,
		Args:              cobra.MaximumNArgs(1),
		ValidArgsFunction: deps.Complete,
		PreRunE:           authenticate,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			w := cmdctx.WorkspaceClient(ctx)
			var requested string
			if len(args) == 1 {
				requested = args[0]
			}
			name, err := deps.ResolveName(ctx, w, requested)
			if err != nil {
				return err
			}
			commands, err := listCommands(ctx, w, name)
			if err != nil {
				return fmt.Errorf("list commands: %w", err)
			}
			if root.OutputType(cmd) == flags.OutputJSON {
				encoder := json.NewEncoder(cmd.OutOrStdout())
				encoder.SetIndent("", "  ")
				return encoder.Encode(commands)
			}
			return writeCommandsTable(cmd.OutOrStdout(), commands)
		},
	}
}

func listCommands(ctx context.Context, w *databricks.WorkspaceClient, name string) ([]sdk.Command, error) {
	// Keep an empty JSON listing as [] instead of null.
	commands := make([]sdk.Command, 0, listCommandsPageSize)
	request := sdk.ListCommandsRequest{Parent: name, PageSize: listCommandsPageSize}
	seen := map[string]bool{}
	for {
		response, err := w.Sandbox.ListCommands(ctx, request)
		if err != nil {
			return nil, err
		}
		commands = append(commands, response.Commands...)
		if response.NextPageToken == "" {
			return commands, nil
		}
		if seen[response.NextPageToken] {
			return nil, fmt.Errorf("the server repeated page token %q", response.NextPageToken)
		}
		seen[response.NextPageToken] = true
		request.PageToken = response.NextPageToken
	}
}

func writeCommandsTable(w io.Writer, commands []sdk.Command) error {
	table := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, "COMMAND ID\tSTATUS\tEXIT CODE\tCOMMAND")
	for _, command := range commands {
		status, exitCode := "running", ""
		if command.Finished {
			status, exitCode = "finished", commandExitCode(command)
		}
		fmt.Fprintf(table, "%s\t%s\t%s\t%s\n", command.CommandId, status, exitCode, commandLine(command))
	}
	return table.Flush()
}

// commandLine quotes each word that has whitespace or a control character, so
// argument boundaries stay visible and a tab or newline can't break the table.
func commandLine(command sdk.Command) string {
	words := make([]string, 0, len(command.Args)+1)
	for _, word := range append([]string{command.Cmd}, command.Args...) {
		if word == "" || strings.ContainsFunc(word, breaksWord) {
			word = strconv.Quote(word)
		}
		words = append(words, word)
	}
	return strings.Join(words, " ")
}

func breaksWord(r rune) bool {
	return unicode.IsSpace(r) || unicode.IsControl(r)
}

// commandExitCode is "-" for a command that failed to start or was killed by a
// signal: the API omits its exit code, and the SDK records an explicit 0 in
// ForceSendFields.
func commandExitCode(command sdk.Command) string {
	if command.ExitCode == 0 && !slices.Contains(command.ForceSendFields, "ExitCode") {
		return "-"
	}
	return strconv.Itoa(command.ExitCode)
}

func newCommandsAttachCommand(deps CommandDependencies, authenticate func(*cobra.Command, []string) error) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "attach [sandbox-id] <command-id>",
		Short: "Follow the output of a command in a Sandbox environment",
		Long: `Replay a command's output from the beginning, then follow it until the
command exits, and exit with its status. Use the command ID that
databricks sandbox exec --detach or databricks sandbox commands list prints.

The sandbox keeps a bounded amount of output per command, and keeps a
finished command's output only for a short time. A sandbox loses its commands
when it stops, so attaching to a stopped sandbox fails. Interrupting the CLI stops
following the command but leaves it running. Failures of the CLI itself exit
with status 255. With -o json the CLI prints one object with the command ID,
status, exit code and captured output once the command exits.

Examples:
  databricks sandbox commands attach 0b6c2a9e-0f2e-4a8f-9b1a-3c7d5e9f1a2b
  databricks sandbox commands attach happy-panda-1234 0b6c2a9e-0f2e-4a8f-9b1a-3c7d5e9f1a2b`,
		Args: func(cmd *cobra.Command, args []string) error {
			return execCLIError(cobra.RangeArgs(1, 2)(cmd, args))
		},
		ValidArgsFunction: deps.Complete,
		PreRunE: func(cmd *cobra.Command, args []string) error {
			return execCLIError(authenticate(cmd, args))
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			requested, commandID := "", args[len(args)-1]
			if len(args) == 2 {
				requested = args[0]
			}
			return attachCommand(cmd, deps, requested, commandID)
		},
	}
	cmd.SetFlagErrorFunc(execFlagError)
	return cmd
}

func attachCommand(cmd *cobra.Command, deps CommandDependencies, requested, commandID string) error {
	ctx := cmd.Context()
	w := cmdctx.WorkspaceClient(ctx)
	name, err := deps.ResolveName(ctx, w, requested)
	if err != nil {
		return execCLIError(err)
	}
	// A sandbox loses its commands when it stops, and the gateway would start a
	// stopped one only to find no command to follow.
	sb, err := w.Sandbox.GetSandbox(ctx, sdk.GetSandboxRequest{Name: name})
	if err != nil {
		return execCLIError(err)
	}
	if sb.Status != nil && sb.Status.State == sdk.SandboxStateSandboxStateStopped {
		return execCLIError(fmt.Errorf("sandbox %s is stopped, so it has no command %s to follow", name, commandID))
	}
	client, err := sandboxexec.New(w, name)
	if err != nil {
		return execCLIError(err)
	}
	defer client.Close()
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	output, err := client.Attach(ctx, commandID, execOutputLifetime)
	if err != nil {
		return execCLIError(fmt.Errorf("attach to command %s: %w", commandID, err))
	}
	exitCode, err := copyCommandOutput(output, commandID, root.OutputType(cmd) == flags.OutputJSON, cmd.OutOrStdout(), cmd.ErrOrStderr())
	if err != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			return execCLIError(fmt.Errorf("stopped following command %s, which keeps running", commandID))
		}
		return execCLIError(fmt.Errorf("follow command %s: %w", commandID, err))
	}
	if exitCode == nil {
		return execCLIError(fmt.Errorf("command %s did not complete", commandID))
	}
	return remoteExitStatus(*exitCode)
}
