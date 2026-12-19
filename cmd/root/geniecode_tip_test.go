package root

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/geniecode"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var genieCodeTip = `
Tip: Try Genie Code CLI, a local coding agent specialized for data and AI work,
with access to your business context. Use it to edit local files, build
resources like apps and pipelines, and answer natural language questions about
your data.
Install Genie Code CLI with the command for your operating system.
macOS or Linux: ` + geniecode.InstallCommandUnix + `
Windows: ` + geniecode.InstallCommandWindows + `
Then run genie in your project folder to get started.
Learn more: https://docs.databricks.com/aws/en/genie-code/genie-code-cli
`

// runAtTerminal runs the CLI with args as a person at a terminal would, with
// a command that writes to both streams and one that fails, and returns what
// it wrote to stderr.
func runAtTerminal(t *testing.T, ctx context.Context, args ...string) (string, error) {
	cli := NewTree(ctx)
	cli.Add(CommandSpec{Use: "hello", Build: func(ctx context.Context, cmd *cobra.Command) {
		cmd.RunE = func(cmd *cobra.Command, args []string) error {
			cmdio.LogString(cmd.Context(), "Said hello.")
			_, err := fmt.Fprintln(cmd.OutOrStdout(), "hello")
			return err
		}
	}})
	cli.Add(CommandSpec{Use: "fail", Build: func(ctx context.Context, cmd *cobra.Command) {
		cmd.RunE = func(cmd *cobra.Command, args []string) error {
			return errors.New("boom")
		}
	}})
	var stdout, stderr bytes.Buffer
	cli.SetIn(cmdio.FakeTTYReader(strings.NewReader("")))
	cli.SetOut(cmdio.FakeTTY(&stdout))
	cli.SetErr(cmdio.FakeTTY(&stderr))
	err := cli.Execute(ctx, args)
	if err == nil {
		assert.Equal(t, "hello\n", stdout.String())
	}
	return ansi.Strip(stderr.String()), err
}

func TestExecuteShowsTheGenieCodeTipAfterTheOutput(t *testing.T) {
	// No coding agent, and no Genie Code CLI on PATH.
	testutil.SetAgentEnv(t)
	ctx := env.WithUserHomeDir(t.Context(), t.TempDir())

	for range 2 {
		out, err := runAtTerminal(t, ctx, "hello")
		require.NoError(t, err)
		assert.Equal(t, "Said hello.\n", out)
	}
	out, err := runAtTerminal(t, ctx, "hello")
	require.NoError(t, err)
	assert.Equal(t, "Said hello.\n"+genieCodeTip, out)

	out, err = runAtTerminal(t, ctx, "hello")
	require.NoError(t, err)
	assert.Equal(t, "Said hello.\n", out)
}

func TestExecuteGenieCodeTipSkipsAFailedCommand(t *testing.T) {
	testutil.SetAgentEnv(t)
	ctx := env.WithUserHomeDir(t.Context(), t.TempDir())

	for range 2 {
		_, err := runAtTerminal(t, ctx, "hello")
		require.NoError(t, err)
	}
	// No tip after an error, and the error doesn't end the streak.
	out, err := runAtTerminal(t, ctx, "fail")
	require.Error(t, err)
	assert.Equal(t, "Error: boom\n", out)

	out, err = runAtTerminal(t, ctx, "hello")
	require.NoError(t, err)
	assert.Equal(t, "Said hello.\n"+genieCodeTip, out)
}
