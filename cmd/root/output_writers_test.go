package root_test

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/env"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newStyledTree returns a tree whose "styled" subcommand writes a lipgloss
// string to its stdout and stderr, the way a command that forgets Renderer.Writer would.
func newStyledTree(ctx context.Context) *root.Tree {
	r := root.NewTree(ctx)
	r.Add(root.CommandSpec{
		Use:   "group",
		Short: "group commands",
		Build: func(_ context.Context, cmd *cobra.Command) {
			cmd.AddCommand(&cobra.Command{
				Use: "styled",
				RunE: func(cmd *cobra.Command, _ []string) error {
					s := lipgloss.NewStyle().Foreground(lipgloss.Color("1")).Render("hi")
					_, _ = fmt.Fprint(cmd.OutOrStdout(), s)
					_, _ = fmt.Fprint(cmd.ErrOrStderr(), s)
					return nil
				},
			})
		},
	})
	return r
}

// terminalEnv pins the environment color is decided from, so a CI runner's
// NO_COLOR or CI variables don't change the result.
func terminalEnv(ctx context.Context) context.Context {
	ctx = env.Set(ctx, "TERM", "xterm-256color")
	ctx = env.Set(ctx, "NO_COLOR", "")
	return env.Set(ctx, "CI", "")
}

func TestSubcommandOutputStripsEscapesWhenNotATerminal(t *testing.T) {
	var out, errOut bytes.Buffer
	ctx := terminalEnv(t.Context())
	r := newStyledTree(ctx)
	r.SetOut(&out)
	r.SetErr(&errOut)

	require.NoError(t, r.Execute(ctx, []string{"group", "styled"}))
	// Root may print its own plain lines before the command; only the styled
	// text is under test, and it must arrive without escapes.
	assert.True(t, strings.HasSuffix(out.String(), "hi"), out.String())
	assert.True(t, strings.HasSuffix(errOut.String(), "hi"), errOut.String())
	assert.NotContains(t, out.String(), "\x1b")
	assert.NotContains(t, errOut.String(), "\x1b")
}

func TestSubcommandOutputKeepsEscapesOnTerminal(t *testing.T) {
	var out, errOut bytes.Buffer
	ctx := terminalEnv(t.Context())
	r := newStyledTree(ctx)
	r.SetOut(cmdio.FakeTTY(&out))
	r.SetErr(cmdio.FakeTTY(&errOut))

	require.NoError(t, r.Execute(ctx, []string{"group", "styled"}))
	assert.Contains(t, out.String(), "\x1b[")
	assert.Contains(t, errOut.String(), "\x1b[")
}
