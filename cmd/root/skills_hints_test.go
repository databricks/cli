package root

import (
	"path/filepath"
	"testing"

	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/clicompat"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/skills"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A cache refresh during a command, such as the auto-install after it, must not
// change skills hints for that run: execute resolves them once.
func TestExecuteSkillHintsOncePerRun(t *testing.T) {
	testutil.CleanupEnvironment(t)
	ctx := env.Set(t.Context(), "DATABRICKS_SKILLS_PREVIEW", "true")
	ctx = env.Set(ctx, "DATABRICKS_CACHE_DIR", t.TempDir())
	path := clicompat.LocalManifestPath(ctx)
	// One entry applies to every CLI version.
	testutil.WriteFile(t, path, `{"0.1.0": {"appkit": "0.84.0", "skills": "0.2.30", "skills_hints": true}}`)

	var before, after bool
	cmd := &cobra.Command{
		Use:           "test",
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			before = skills.HintsEnabled(cmd.Context())
			testutil.WriteFile(t, path, `{"0.1.0": {"appkit": "0.84.0", "skills": "0.2.30"}}`)
			after = skills.HintsEnabled(cmd.Context())
			return nil
		},
	}
	require.NoError(t, execute(ctx, cmd, nil))
	require.True(t, before)
	assert.True(t, after, "a cache refresh during the command changed skills hints for that run")
}

// A command run without execute has no deferred-hint slot and prints no skills notice.
func TestStartAgentHintWithoutSlotPrintsNoSkillsHint(t *testing.T) {
	testutil.SetAgentEnv(t, "CLAUDECODE", "1")
	dir := t.TempDir()
	const manifest = `{"version": "0.0.1", "skills": {"demo": {"version": "0.0.1", "description": "A skill for tests.", "files": ["SKILL.md"], "commands": ["clusters"]}}}`
	testutil.WriteFile(t, filepath.Join(dir, "manifest.json"), manifest)
	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	ctx = env.Set(ctx, "DATABRICKS_SKILLS_PREVIEW", "1")
	ctx = env.Set(ctx, "DATABRICKS_SKILLS_HINTS", "1")
	ctx = env.Set(ctx, "DATABRICKS_SKILLS_HINTS_CONTEXTUAL", "1")
	ctx = env.Set(ctx, "DATABRICKS_SKILLS_DIR", dir)
	ctx = env.WithUserHomeDir(ctx, t.TempDir())
	ctx = env.Set(ctx, "DATABRICKS_CACHE_DIR", t.TempDir())

	cmd := &cobra.Command{Use: "clusters"}
	(&cobra.Command{Use: "databricks"}).AddCommand(cmd)
	startAgentHint(ctx, cmd, nil)
	assert.Empty(t, stderr.String())
}

func TestStartAgentHintDefersNativeInstallHintWithSkillsPreview(t *testing.T) {
	testutil.SetAgentEnv(t, "CLAUDECODE", "1")
	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	ctx = env.Set(ctx, "DATABRICKS_SKILLS_PREVIEW", "1")
	ctx = env.Set(ctx, "DATABRICKS_SKILLS_HINTS", "1")
	ctx = env.Set(ctx, "CLAUDE_CODE_CHILD_SESSION", "1")
	ctx = env.Set(ctx, "CLAUDE_CODE_SESSION_ID", "session")
	ctx = env.Set(ctx, "CI", "false")
	ctx = env.WithUserHomeDir(ctx, t.TempDir())
	ctx = env.Set(ctx, "DATABRICKS_CACHE_DIR", t.TempDir())

	cmd := &cobra.Command{Use: "clusters"}
	(&cobra.Command{Use: "databricks"}).AddCommand(cmd)
	var deferred func(bool)
	startAgentHint(ctx, cmd, &deferred)
	assert.Empty(t, stderr.String())
	require.NotNil(t, deferred)
	deferred(false)
	assert.Equal(t, `<claude-code-hint v="1" type="plugin" value="databricks@claude-plugins-official" />`+"\n", stderr.String())
}
