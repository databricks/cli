package root_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/aitools/installer/consent"
	"github.com/databricks/cli/libs/env"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newAfterCommandTestRoot(t *testing.T, opts ...root.TreeOption) *root.Tree {
	r := root.NewTree(t.Context(), opts...)
	r.SetOut(io.Discard)
	r.SetErr(io.Discard)
	r.Add(root.CommandSpec{
		Use:   "jobs",
		Short: "jobs commands",
		Build: func(ctx context.Context, cmd *cobra.Command) {
			cmd.AddCommand(&cobra.Command{Use: "ok", RunE: func(*cobra.Command, []string) error { return nil }})
			cmd.AddCommand(&cobra.Command{Use: "fail", RunE: func(*cobra.Command, []string) error { return errors.New("failed") }})
			// login stands in for `auth login`, which runs the AfterLogin hook once
			// it saved a profile.
			cmd.AddCommand(&cobra.Command{Use: "login", RunE: func(cmd *cobra.Command, _ []string) error {
				root.RunAfterLogin(cmd, "saved-profile")
				return nil
			}})
		},
	})
	return r
}

func TestPostRunCallsAfterCommandWithTheCommand(t *testing.T) {
	var ran []string
	tree := newAfterCommandTestRoot(t, root.WithAfterCommand(func(_ context.Context, cmd *cobra.Command) os.Signal {
		ran = append(ran, cmd.CommandPath())
		return nil
	}))

	err := tree.Execute(t.Context(), []string{"jobs", "ok"})
	require.NoError(t, err)
	assert.Equal(t, []string{"databricks jobs ok"}, ran)
}

func TestPostRunSkipsAfterCommandAfterAFailedCommand(t *testing.T) {
	var ran []string
	tree := newAfterCommandTestRoot(t, root.WithAfterCommand(func(_ context.Context, cmd *cobra.Command) os.Signal {
		ran = append(ran, cmd.CommandPath())
		return nil
	}))

	err := tree.Execute(t.Context(), []string{"jobs", "fail"})
	require.Error(t, err)
	assert.Empty(t, ran)
}

func TestPostRunSkipsAfterCommandForHelpVersionAndParentCommands(t *testing.T) {
	for _, args := range [][]string{
		{"--help"},
		{"jobs", "--help"},
		{"--version"},
		{"jobs"},
	} {
		var ran []string
		tree := newAfterCommandTestRoot(t, root.WithAfterCommand(func(_ context.Context, cmd *cobra.Command) os.Signal {
			ran = append(ran, cmd.CommandPath())
			return nil
		}))

		err := tree.Execute(t.Context(), args)
		require.NoError(t, err, args)
		assert.Empty(t, ran, args)
	}
}

func TestPostRunWithoutAfterCommand(t *testing.T) {
	err := newAfterCommandTestRoot(t).Execute(t.Context(), []string{"jobs", "ok"})
	assert.NoError(t, err)
}

// Tree.Execute puts a decline record in the command context so a "no" is
// honored in post-run and by the deferred install hint even when storing it
// fails.
func TestExecuteCarriesDeclineRecordWhenStoreFails(t *testing.T) {
	testutil.SetAgentEnv(t, "CLAUDECODE", "1")
	home := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(home, ".databricks"), []byte("not a dir"), 0o600))
	ctx := env.WithUserHomeDir(t.Context(), home)
	ctx = env.Set(ctx, "DATABRICKS_CACHE_DIR", t.TempDir())
	ctx = env.Set(ctx, "DATABRICKS_CACHE_ENABLED", "true")
	ctx = env.Set(ctx, "CLAUDE_CODE_SESSION_ID", "sess-decline")

	var postRunDeclined bool
	r := root.NewTree(ctx, root.WithAfterCommand(func(ctx context.Context, _ *cobra.Command) os.Signal {
		postRunDeclined = consent.Declined(ctx)
		return nil
	}))
	var stderr bytes.Buffer
	r.SetOut(io.Discard)
	r.SetErr(&stderr)
	r.Add(root.CommandSpec{
		Use: "apps",
		Build: func(_ context.Context, cmd *cobra.Command) {
			cmd.AddCommand(&cobra.Command{
				Use: "init",
				RunE: func(cmd *cobra.Command, _ []string) error {
					_, err := consent.Decline(cmd.Context())
					require.Error(t, err)
					assert.True(t, consent.Declined(cmd.Context()))
					return nil
				},
			})
		},
	})

	require.NoError(t, r.Execute(ctx, []string{"apps", "init"}))
	assert.True(t, postRunDeclined, "post-run hook must see the decline record")
	assert.NotContains(t, stderr.String(), "databricks aitools install", "deferred hint must stay silent after a decline")
}

func TestRunAfterLoginCallsTheHookWithTheProfile(t *testing.T) {
	var got []string
	tree := newAfterCommandTestRoot(t, root.WithAfterLogin(func(cmd *cobra.Command, profile string) os.Signal {
		got = append(got, cmd.CommandPath()+" "+profile)
		return nil
	}))

	err := tree.Execute(t.Context(), []string{"jobs", "login"})
	require.NoError(t, err)
	assert.Equal(t, []string{"databricks jobs login saved-profile"}, got)
}

// A signal that stopped the AfterLogin hook ends the CLI by that signal: the
// post-command hook does not run, and Execute returns it once telemetry is
// uploaded.
func TestRunAfterLoginSignalSkipsAfterCommand(t *testing.T) {
	var afterCommand []string
	tree := newAfterCommandTestRoot(t,
		root.WithAfterLogin(func(*cobra.Command, string) os.Signal { return os.Interrupt }),
		root.WithAfterCommand(func(_ context.Context, cmd *cobra.Command) os.Signal {
			afterCommand = append(afterCommand, cmd.CommandPath())
			return nil
		}),
	)

	err := tree.Execute(t.Context(), []string{"jobs", "login"})
	exit, ok := errors.AsType[*root.SignalExit](err)
	require.True(t, ok, "Execute = %v, want *root.SignalExit", err)
	assert.Equal(t, os.Interrupt, exit.Signal)
	assert.Empty(t, afterCommand)
}

func TestRunAfterLoginWithoutAHook(t *testing.T) {
	var afterCommand []string
	tree := newAfterCommandTestRoot(t, root.WithAfterCommand(func(_ context.Context, cmd *cobra.Command) os.Signal {
		afterCommand = append(afterCommand, cmd.CommandPath())
		return nil
	}))

	err := tree.Execute(t.Context(), []string{"jobs", "login"})
	require.NoError(t, err)
	assert.Equal(t, []string{"databricks jobs login"}, afterCommand)
}
