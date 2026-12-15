package aircmd

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/env"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestNewRegistersAllSubcommands asserts the `air` command wires up every
// expected subcommand, so none is accidentally dropped from New.
func TestNewRegistersAllSubcommands(t *testing.T) {
	registered := make(map[string]bool)
	for _, c := range root.NewCommand(t.Context(), Spec).Commands() {
		registered[c.Name()] = true
	}

	want := []string{"run", "get", "list", "pools", "logs", "cancel", "models", "serve", "convert-to-dabs", "images", "recap2026"}
	for _, name := range want {
		assert.True(t, registered[name], "subcommand %q is not registered", name)
	}
	assert.Len(t, registered, len(want), "unexpected number of subcommands")
}

func TestNewHelpMetadata(t *testing.T) {
	cmd := root.NewCommand(t.Context(), Spec)

	assert.Equal(t, "development", cmd.GroupID)
	assert.Equal(t, "Run and manage AI Runtime workloads on serverless GPU compute", cmd.Short)
}

// TestNewGroupsSubcommands asserts every subcommand is listed under a help
// heading, so none falls into cobra's catch-all "Additional Commands".
func TestNewGroupsSubcommands(t *testing.T) {
	cmd := root.NewCommand(t.Context(), Spec)
	groups := map[string]string{}
	for _, g := range cmd.Groups() {
		groups[g.ID] = g.Title
	}
	for _, c := range cmd.Commands() {
		assert.Contains(t, groups, c.GroupID, "subcommand %q has no help group", c.Name())
	}
	assert.Equal(t, capacityGroupID, findSubcommand(t, cmd, "pools").GroupID)
	assert.Equal(t, runGroupID, findSubcommand(t, cmd, "run").GroupID)
}

func TestHelpFooterOnlyOnAirCommand(t *testing.T) {
	ctx := env.Set(t.Context(), "DATABRICKS_SKILLS_HINTS", "0")
	cmd := root.NewCommand(ctx, Spec)
	cmd.SetContext(ctx)
	var airOut bytes.Buffer
	cmd.SetOut(&airOut)
	cmd.HelpFunc()(cmd, nil)
	assert.Contains(t, airOut.String(), "Learn more:")
	assert.Contains(t, airOut.String(), "databricks air run -h config")

	list := findSubcommand(t, cmd, "list")
	list.SetContext(ctx)
	var listOut bytes.Buffer
	list.SetOut(&listOut)
	list.HelpFunc()(list, nil)
	assert.True(t, strings.HasPrefix(listOut.String(), "List active runs"))
	assert.NotContains(t, listOut.String(), "Learn more:")
}

func findSubcommand(t *testing.T, parent *cobra.Command, name string) *cobra.Command {
	t.Helper()
	for _, c := range parent.Commands() {
		if c.Name() == name {
			return c
		}
	}
	t.Fatalf("subcommand %q not found", name)
	return nil
}

func TestRunErrorIncludesDebugTip(t *testing.T) {
	originalErr := errors.New("failed")
	runCommand := &cobra.Command{
		Use: "run [arg]",
		RunE: func(cmd *cobra.Command, args []string) error {
			return originalErr
		},
	}
	airCommand := &cobra.Command{Use: "air"}
	airCommand.AddCommand(runCommand)
	wrapRunErrorWithDebugTip(runCommand)
	rootCommand := &cobra.Command{Use: "databricks"}
	rootCommand.PersistentFlags().Bool("debug", false, "")
	rootCommand.AddCommand(airCommand)

	err := runCommand.RunE(runCommand, []string{"secret-value"})

	assert.ErrorIs(t, err, originalErr)
	assert.Contains(t, err.Error(), "use the --debug flag")
	assert.Contains(t, err.Error(), "databricks --debug air run …")
	assert.NotContains(t, err.Error(), "secret-value")
}

func TestRunErrorOmitsDebugTipWhenDebugEnabled(t *testing.T) {
	originalErr := errors.New("failed")
	runCommand := &cobra.Command{
		Use: "run",
		RunE: func(cmd *cobra.Command, args []string) error {
			return originalErr
		},
	}
	airCommand := &cobra.Command{Use: "air"}
	airCommand.AddCommand(runCommand)
	wrapRunErrorWithDebugTip(runCommand)
	rootCommand := &cobra.Command{Use: "databricks"}
	rootCommand.PersistentFlags().Bool("debug", true, "")
	rootCommand.AddCommand(airCommand)

	err := runCommand.RunE(runCommand, nil)

	assert.Same(t, originalErr, err)
	assert.NotContains(t, err.Error(), "use the --debug flag")
}

func TestRunHelpPointsToAgentSkill(t *testing.T) {
	// This test does not isolate the host environment, so an exported switch would hide the skill line.
	ctx := env.Set(t.Context(), "DATABRICKS_CLI_DISABLE_AGENT_FEATURES", "")
	ctx = env.Set(ctx, "DATABRICKS_NOT_AN_AGENT", "")
	ctx = env.Set(ctx, "DATABRICKS_SKILLS_HINTS", "0")
	run := findSubcommand(t, root.NewCommand(ctx, Spec), "run")
	run.SetContext(ctx)
	var out bytes.Buffer
	run.SetOut(&out)
	run.HelpFunc()(run, nil)
	assert.Contains(t, out.String(), "databricks-ai-runtime skill")
	assert.Contains(t, out.String(), "  "+skillInstallCommand+"\n")
}

// TestHelpSkillsFooterForNestedGroup asserts a group below air gets its own
// footer from the catalog, since subcommands inherit air's help func. air
// itself is not mapped here, so it keeps the hard-coded skill line.
func TestHelpSkillsFooterForNestedGroup(t *testing.T) {
	dir := t.TempDir()
	manifest := `{"version": "0.0.1", "skills": {"pools-skill": {"version": "0.0.1", "description": "A skill for tests.", "files": ["SKILL.md"], "commands": ["air pools"]}}}`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(manifest), 0o644))
	ctx := env.Set(t.Context(), "DATABRICKS_SKILLS_PREVIEW", "1")
	ctx = env.Set(ctx, "DATABRICKS_SKILLS_HINTS", "1")
	// This test does not isolate the host environment, so an exported switch would turn the footer off.
	ctx = env.Set(ctx, "DATABRICKS_CLI_DISABLE_AGENT_FEATURES", "")
	ctx = env.Set(ctx, "DATABRICKS_NOT_AN_AGENT", "")
	// These tests assert the generic footer, which the smart hint replaces by
	// default: the switch off keeps them independent of the agent running them.
	ctx = env.Set(ctx, "DATABRICKS_SKILLS_HINTS_CONTEXTUAL", "0")
	ctx = env.Set(ctx, "DATABRICKS_SKILLS_DIR", dir)

	// Under a databricks root, the group key is "air pools", as in the CLI.
	databricks := &cobra.Command{Use: "databricks"}
	cmd := root.NewCommand(ctx, Spec)
	databricks.AddCommand(cmd)
	databricks.SetContext(ctx)
	cmd.SetContext(ctx)
	pools := findSubcommand(t, cmd, "pools")
	pools.SetContext(ctx)
	var poolsOut bytes.Buffer
	pools.SetOut(&poolsOut)
	pools.HelpFunc()(pools, nil)
	assert.Contains(t, poolsOut.String(), "Coding agents: read the skills for this command group before you use it.\n  databricks skills read pools-skill\n")

	var airOut bytes.Buffer
	cmd.SetOut(&airOut)
	cmd.HelpFunc()(cmd, nil)
	assert.Contains(t, airOut.String(), "  Coding agent skill       databricks aitools install")
	assert.NotContains(t, airOut.String(), "databricks skills read")
}

// A config field page, which `air --help` points agents to for writing the
// workload YAML, ends with the skill footer too, as `air run --help` does.
func TestRunFieldHelpHasSkillsFooter(t *testing.T) {
	dir := t.TempDir()
	manifest := `{"version": "0.0.1", "skills": {"air-skill": {"version": "0.0.1", "description": "A skill for tests.", "files": ["SKILL.md"], "commands": ["air"]}}}`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(manifest), 0o644))
	ctx := env.Set(t.Context(), "DATABRICKS_SKILLS_PREVIEW", "1")
	ctx = env.Set(ctx, "DATABRICKS_SKILLS_HINTS", "1")
	ctx = env.Set(ctx, "DATABRICKS_CLI_DISABLE_AGENT_FEATURES", "")
	ctx = env.Set(ctx, "DATABRICKS_NOT_AN_AGENT", "")
	ctx = env.Set(ctx, "DATABRICKS_SKILLS_HINTS_CONTEXTUAL", "0")
	ctx = env.Set(ctx, "DATABRICKS_SKILLS_DIR", dir)

	databricks := &cobra.Command{Use: "databricks"}
	cmd := root.NewCommand(ctx, Spec)
	databricks.AddCommand(cmd)
	databricks.SetContext(ctx)
	cmd.SetContext(ctx)
	run := findSubcommand(t, cmd, "run")
	run.SetContext(ctx)
	require.NoError(t, run.ParseFlags([]string{"config"}))
	var out bytes.Buffer
	run.SetOut(&out)
	run.HelpFunc()(run, nil)
	assert.Contains(t, out.String(), "Coding agents: read the skills for this command group before you use it.\n  databricks skills read air-skill\n")
}
