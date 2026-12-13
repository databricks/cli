package root_test

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/databricks/cli/cmd"
	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/cmd/workspace"
	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/fakeworkspace"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeWorkspaceCommandsFile lists the runnable commands that run in fake workspace mode without
// getting their client from root.MustWorkspaceClient. Each was checked to go through the fake.
// A command added to it needs the same check.
const fakeWorkspaceCommandsFile = "testdata/fake_workspace_commands.txt"

func getsClientFromMustWorkspaceClient(c *cobra.Command) bool {
	return c.PreRunE != nil && reflect.ValueOf(c.PreRunE).Pointer() == reflect.ValueOf(root.MustWorkspaceClient).Pointer()
}

// isGroup reports whether c only groups its subcommands.
func isGroup(c *cobra.Command) bool {
	return c.RunE != nil && reflect.ValueOf(c.RunE).Pointer() == reflect.ValueOf(root.ReportUnknownSubcommand).Pointer()
}

func TestFakeWorkspaceTopLevelCommands(t *testing.T) {
	cli := root.BuildAll(t.Context(), cmd.New(t.Context()))

	generated := map[string]bool{}
	for _, spec := range workspace.All() {
		generated[spec.Name()] = true
	}

	var runs []string
	for _, c := range cli.Commands() {
		if root.RunsInFakeWorkspaceMode(c) && !generated[c.Name()] {
			runs = append(runs, c.Name())
		}
	}
	slices.Sort(runs)
	// Every other top-level command refuses, so a new one refuses until someone decides.
	assert.Equal(t, []string{"api", "bundle", "completion", "fs", "version"}, runs)
}

func TestFakeWorkspaceCommandsWithClientsOfTheirOwn(t *testing.T) {
	cli := root.BuildAll(t.Context(), cmd.New(t.Context()))

	var paths []string
	queue := []*cobra.Command{cli}
	for len(queue) > 0 {
		c := queue[0]
		queue = append(queue[1:], c.Commands()...)
		if c == cli || !c.Runnable() || isGroup(c) || !root.RunsInFakeWorkspaceMode(c) || getsClientFromMustWorkspaceClient(c) {
			continue
		}
		paths = append(paths, c.CommandPath())
	}
	slices.Sort(paths)
	got := strings.Join(paths, "\n") + "\n"

	if os.Getenv("UPDATE_FAKE_WORKSPACE_COMMANDS") != "" {
		require.NoError(t, os.MkdirAll(filepath.Dir(fakeWorkspaceCommandsFile), 0o755))
		require.NoError(t, os.WriteFile(fakeWorkspaceCommandsFile, []byte(got), 0o644))
	}
	want, err := os.ReadFile(fakeWorkspaceCommandsFile)
	require.NoError(t, err)
	assert.Equal(t, string(want), got, "the commands that run in fake workspace mode outside root.MustWorkspaceClient changed; check that each new one goes through the fake or refuses, then run with UPDATE_FAKE_WORKSPACE_COMMANDS=1")
}

// The default deny runs in the root's PersistentPreRunE. Cobra runs only the nearest persistent
// pre-run hook, so a command with one of its own would skip it.
func TestFakeWorkspaceNoCommandSkipsRootHook(t *testing.T) {
	cli := root.BuildAll(t.Context(), cmd.New(t.Context()))
	queue := cli.Commands()
	for len(queue) > 0 {
		c := queue[0]
		queue = append(queue[1:], c.Commands()...)
		assert.Nil(t, c.PersistentPreRun, "%s has its own PersistentPreRun", c.CommandPath())
		assert.Nil(t, c.PersistentPreRunE, "%s has its own PersistentPreRunE", c.CommandPath())
	}
}

func TestFakeWorkspaceRefusedCommands(t *testing.T) {
	for _, args := range [][]string{
		{"auth", "login", "--host", "https://my-workspace.test"},
		{"auth", "token"},
		{"auth", "describe"},
		{"configure", "--host", "https://my-workspace.test"},
		{"labs", "list"},
		{"account", "users", "list"},
		{"sync", ".", "/Workspace/x"},
		{"apps", "logs", "my-app"},
		{"apps", "dev-remote"},
		{"environments", "setup-local"},
		{"genie", "ask", "hello"},
		{"bundle", "init", "app-appkit"},
		{"version", "--check"},
		{"__complete", "jobs", "get", ""},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			testutil.CleanupEnvironment(t)
			t.Setenv("DATABRICKS_CONFIG_FILE", filepath.Join(t.TempDir(), "missing"))
			t.Setenv(fakeworkspace.EnvVar, "")
			t.Chdir(t.TempDir())

			ctx := t.Context()
			cli := cmd.New(ctx)
			var stdout, stderr bytes.Buffer
			cli.SetOut(&stdout)
			cli.SetErr(&stderr)
			err := cli.Execute(ctx, args)

			require.ErrorAs(t, err, &fakeworkspace.NotSupportedError{})
			assert.Contains(t, stderr.String(), "is not available in fake workspace mode (DATABRICKS_EXPERIMENTAL_FAKE_WORKSPACE is set)")
			assert.Empty(t, stdout.String())

			// A refused command opens no fake: it prints only its refusal and writes nothing.
			assert.NotContains(t, stderr.String(), "Using fake workspace")
			assert.NoDirExists(t, ".databricks")
		})
	}
}

func TestFakeWorkspaceRefusalNamesCommand(t *testing.T) {
	testutil.CleanupEnvironment(t)
	t.Setenv(fakeworkspace.EnvVar, "")
	ctx := t.Context()
	cli := cmd.New(ctx)
	cli.SetOut(&bytes.Buffer{})
	var stderr bytes.Buffer
	cli.SetErr(&stderr)

	err := cli.Execute(ctx, []string{"auth", "login"})
	assert.EqualError(t, err, `"databricks auth login" is not available in fake workspace mode (DATABRICKS_EXPERIMENTAL_FAKE_WORKSPACE is set)`)
}
