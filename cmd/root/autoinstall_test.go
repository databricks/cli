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
	"github.com/databricks/cli/libs/aitools/autoinstall"
	"github.com/databricks/cli/libs/aitools/installer/consent"
	"github.com/databricks/cli/libs/env"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// setAutoInstallRun replaces autoinstall.Run for the test. The variable is
// global, so tests that call it must not run in parallel.
func setAutoInstallRun(t *testing.T, run func(*cobra.Command) os.Signal) {
	prev := autoinstall.Run
	autoinstall.Run = run
	t.Cleanup(func() { autoinstall.Run = prev })
}

func newAutoInstallTestRoot(t *testing.T) *root.Tree {
	r := root.NewTree(t.Context())
	r.SetOut(io.Discard)
	r.SetErr(io.Discard)
	r.Add(root.CommandSpec{
		Use:   "jobs",
		Short: "jobs commands",
		Build: func(ctx context.Context, cmd *cobra.Command) {
			cmd.AddCommand(&cobra.Command{Use: "ok", RunE: func(*cobra.Command, []string) error { return nil }})
			cmd.AddCommand(&cobra.Command{Use: "fail", RunE: func(*cobra.Command, []string) error { return errors.New("failed") }})
		},
	})
	return r
}

func TestPostRunCallsAutoInstallWithTheCommand(t *testing.T) {
	var ran []string
	setAutoInstallRun(t, func(cmd *cobra.Command) os.Signal {
		ran = append(ran, cmd.CommandPath())
		return nil
	})

	err := newAutoInstallTestRoot(t).Execute(t.Context(), []string{"jobs", "ok"})
	require.NoError(t, err)
	assert.Equal(t, []string{"databricks jobs ok"}, ran)
}

func TestPostRunSkipsAutoInstallAfterAFailedCommand(t *testing.T) {
	var ran []string
	setAutoInstallRun(t, func(cmd *cobra.Command) os.Signal {
		ran = append(ran, cmd.CommandPath())
		return nil
	})

	err := newAutoInstallTestRoot(t).Execute(t.Context(), []string{"jobs", "fail"})
	require.Error(t, err)
	assert.Empty(t, ran)
}

func TestPostRunWithoutAutoInstall(t *testing.T) {
	setAutoInstallRun(t, nil)

	err := newAutoInstallTestRoot(t).Execute(t.Context(), []string{"jobs", "ok"})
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
	setAutoInstallRun(t, func(cmd *cobra.Command) os.Signal {
		postRunDeclined = consent.Declined(cmd.Context())
		return nil
	})

	r := root.NewTree(ctx)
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
