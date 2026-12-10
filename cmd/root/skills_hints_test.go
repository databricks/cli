package root

import (
	"bytes"
	"errors"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/clicompat"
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

// setSkillsHintEnv makes the caller Claude Code with skill hints on (when
// hints is set) and the libs/skills fixture catalog, in which alpha maps jobs.
// HOME and the cache are isolated, so no tooling is installed and no throttle
// marker is set.
func setSkillsHintEnv(t *testing.T, hints bool) {
	fixture, err := filepath.Abs("../../libs/skills/testdata/release")
	require.NoError(t, err)
	testutil.SetAgentEnv(t, "CLAUDECODE", "1")
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("DATABRICKS_CACHE_DIR", t.TempDir())
	t.Setenv("DATABRICKS_SKILLS_DIR", fixture)
	t.Setenv("DATABRICKS_SKILLS_PREVIEW", "1")
	if hints {
		t.Setenv("DATABRICKS_SKILLS_HINTS", "1")
	} else {
		t.Setenv("DATABRICKS_SKILLS_HINTS", "0")
	}
}

// executeOnRoot runs `databricks <name>` through execute on the real root
// command and returns its stdout and stderr.
func executeOnRoot(t *testing.T, name string, run func(cmd *cobra.Command) error) (string, string, error) {
	ctx := t.Context()
	root := newRootCommand(ctx)
	root.AddCommand(&cobra.Command{
		Use:  name,
		RunE: func(cmd *cobra.Command, args []string) error { return run(cmd) },
	})
	var stdout, stderr bytes.Buffer
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	err := execute(ctx, root, []string{name})
	return stdout.String(), stderr.String(), err
}

func TestExecuteSkillsHintPrintsAfterTheOutput(t *testing.T) {
	setSkillsHintEnv(t, true)
	stdout, stderr, err := executeOnRoot(t, "jobs", func(cmd *cobra.Command) error {
		_, err := cmd.ErrOrStderr().Write([]byte("Validation OK!\n"))
		return err
	})
	require.NoError(t, err)
	assert.Empty(t, stdout)
	assert.Equal(t, "Validation OK!\nBefore you work with Databricks, run: databricks skills list\n", stderr)
}

func TestExecuteSkillsHintPrintsAfterTheError(t *testing.T) {
	setSkillsHintEnv(t, true)
	_, stderr, err := executeOnRoot(t, "jobs", func(cmd *cobra.Command) error {
		return errors.New("boom")
	})
	require.Error(t, err)
	assert.Equal(t, "Error: boom\nBefore you work with Databricks, run: databricks skills list\n", stderr)
}

// With skill hints off, the install hint keeps its place before the output.
func TestExecuteInstallHintPrintsBeforeTheOutput(t *testing.T) {
	setSkillsHintEnv(t, false)
	_, stderr, err := executeOnRoot(t, "jobs", func(cmd *cobra.Command) error {
		_, err := cmd.ErrOrStderr().Write([]byte("Validation OK!\n"))
		return err
	})
	require.NoError(t, err)
	assert.Equal(t, "Databricks skills are not installed. To work with Databricks reliably, first run: databricks aitools install\nValidation OK!\n", stderr)
}
