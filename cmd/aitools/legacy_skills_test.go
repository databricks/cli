package aitools

import (
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/dbr"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/telemetry"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLegacySkillsInstallDelegatesToInstall(t *testing.T) {
	setupTestAgents(t)
	calls := setupInstallMock(t)

	ctx := telemetry.WithNewLogger(dbr.MockRuntime(cmdio.MockDiscard(t.Context()), dbr.Environment{}))
	cmd := newLegacySkillsInstallCmd()
	cmd.SetContext(ctx)

	err := cmd.RunE(cmd, nil)
	require.NoError(t, err)

	require.Len(t, *calls, 1)
	assert.Len(t, (*calls)[0].agents, 2)
	// The alias adds --skills-only itself, so its users did not decline the
	// plugin: the choice is not recorded and update still migrates them.
	assert.False(t, (*calls)[0].opts.SkillsOnly)
}

func TestLegacySkillsInstallForwardsSkillName(t *testing.T) {
	setupTestAgents(t)
	calls := setupInstallMock(t)

	ctx := telemetry.WithNewLogger(dbr.MockRuntime(cmdio.MockDiscard(t.Context()), dbr.Environment{}))
	cmd := newLegacySkillsInstallCmd()
	cmd.SetContext(ctx)

	err := cmd.RunE(cmd, []string{"databricks"})
	require.NoError(t, err)

	require.Len(t, *calls, 1)
	assert.Equal(t, []string{"databricks"}, (*calls)[0].opts.SpecificSkills)
}

func TestLegacySkillsInstallExecuteNoArgs(t *testing.T) {
	setupTestAgents(t)
	calls := setupInstallMock(t)

	ctx := telemetry.WithNewLogger(dbr.MockRuntime(cmdio.MockDiscard(t.Context()), dbr.Environment{}))
	cmd := newLegacySkillsInstallCmd()
	cmd.SetContext(ctx)
	cmd.SetArgs([]string{})

	err := cmd.Execute()
	require.NoError(t, err)

	require.Len(t, *calls, 1)
	assert.Len(t, (*calls)[0].agents, 2)
	assert.Nil(t, (*calls)[0].opts.SpecificSkills)
}

func TestLegacySkillsInstallExecuteWithSkillName(t *testing.T) {
	setupTestAgents(t)
	calls := setupInstallMock(t)

	ctx := telemetry.WithNewLogger(dbr.MockRuntime(cmdio.MockDiscard(t.Context()), dbr.Environment{}))
	cmd := newLegacySkillsInstallCmd()
	cmd.SetContext(ctx)
	cmd.SetArgs([]string{"databricks"})

	err := cmd.Execute()
	require.NoError(t, err)

	require.Len(t, *calls, 1)
	assert.Equal(t, []string{"databricks"}, (*calls)[0].opts.SpecificSkills)
}

func TestLegacySkillsInstallForwardsExperimental(t *testing.T) {
	setupTestAgents(t)
	calls := setupInstallMock(t)

	ctx := telemetry.WithNewLogger(dbr.MockRuntime(cmdio.MockDiscard(t.Context()), dbr.Environment{}))
	cmd := newLegacySkillsInstallCmd()
	cmd.SetContext(ctx)
	cmd.SetArgs([]string{"--experimental"})

	err := cmd.Execute()
	require.NoError(t, err)

	require.Len(t, *calls, 1)
	assert.True(t, (*calls)[0].opts.IncludeExperimental, "--experimental should be forwarded")
}

func TestLegacySkillsInstallExecuteRejectsTwoArgs(t *testing.T) {
	ctx := telemetry.WithNewLogger(dbr.MockRuntime(cmdio.MockDiscard(t.Context()), dbr.Environment{}))
	cmd := newLegacySkillsInstallCmd()
	cmd.SetContext(ctx)
	cmd.SetArgs([]string{"a", "b"})
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true

	err := cmd.Execute()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "accepts at most 1 arg")
}

func TestLegacySkillsListDelegatesToListFn(t *testing.T) {
	orig := listSkillsFn
	t.Cleanup(func() { listSkillsFn = orig })

	called := false
	listSkillsFn = func(cmd *cobra.Command, scope string) error {
		called = true
		return nil
	}

	ctx := telemetry.WithNewLogger(dbr.MockRuntime(cmdio.MockDiscard(t.Context()), dbr.Environment{}))
	cmd := newLegacySkillsListCmd()
	cmd.SetContext(ctx)

	err := cmd.RunE(cmd, nil)
	require.NoError(t, err)
	assert.True(t, called)
}

// Root uploads telemetry from the alias command's context, so the config the
// delegated install resolves for its telemetry must end up there.
func TestLegacySkillsInstallKeepsTelemetryAuthConfig(t *testing.T) {
	setupTestAgents(t)
	setupInstallMock(t)
	setTelemetryAuth(t, time.Second, func(cmd *cobra.Command, args []string) error {
		cmd.SetContext(cmdctx.SetConfigUsed(cmd.Context(), &config.Config{Host: "https://ws.test"}))
		return nil
	})

	ctx := telemetry.WithNewLogger(dbr.MockRuntime(cmdio.MockDiscard(t.Context()), dbr.Environment{}))
	ctx = env.Set(ctx, "DATABRICKS_CLI_DISABLE_TELEMETRY", "")
	cmd := newLegacySkillsInstallCmd()
	cmd.SetContext(ctx)
	cmd.SetArgs([]string{})

	require.NoError(t, cmd.Execute())
	require.True(t, cmdctx.HasConfigUsed(cmd.Context()))
	assert.Equal(t, "https://ws.test", cmdctx.ConfigUsed(cmd.Context()).Host)
}

// The alias runs a detached install command, so cobra must not print the
// error or usage itself: root prints the returned error once.
func TestLegacySkillsInstallPrintsNoErrorOrUsageItself(t *testing.T) {
	isolateAgents(t)
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)
	t.Setenv("USERPROFILE", tmp)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tmp, ".config"))
	fakeBinsOnPath(t) // no agent detected

	r, w, err := os.Pipe()
	require.NoError(t, err)
	origStderr, origStdout := os.Stderr, os.Stdout
	os.Stderr, os.Stdout = w, w
	t.Cleanup(func() { os.Stderr, os.Stdout = origStderr, origStdout })

	ctx := telemetry.WithNewLogger(dbr.MockRuntime(cmdio.MockDiscard(t.Context()), dbr.Environment{}))
	cmd := newLegacySkillsInstallCmd()
	cmd.SetContext(ctx)
	runErr := cmd.RunE(cmd, nil)
	os.Stderr, os.Stdout = origStderr, origStdout
	require.NoError(t, w.Close())
	out, err := io.ReadAll(r)
	require.NoError(t, err)

	require.ErrorIs(t, runErr, errNoAgentSetUp)
	assert.NotContains(t, string(out), "Error:")
	assert.NotContains(t, string(out), "Usage:")
}
