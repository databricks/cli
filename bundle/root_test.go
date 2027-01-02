package bundle

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/env"
	"github.com/stretchr/testify/require"
)

func TestRootFromEnv(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	t.Setenv(env.RootVariable, dir)

	// The bundle root must contain a configuration file.
	f, err := os.Create(filepath.Join(dir, config.FileNames[0]))
	require.NoError(t, err)
	f.Close()

	// It should pull the root from the environment variable.
	root, diags := mustGetRoot(ctx)
	require.NoError(t, diags.Error())
	require.Equal(t, root, dir)
}

func TestRootFromEnvDoesntExist(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	t.Setenv(env.RootVariable, filepath.Join(dir, "doesntexist"))

	// It should pull the root from the environment variable.
	_, diags := mustGetRoot(ctx)
	require.True(t, diags.HasError())
	require.Contains(t, diags[0].Summary, "Invalid bundle root")
}

func TestRootFromEnvIsFile(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	f, err := os.Create(filepath.Join(dir, "invalid"))
	require.NoError(t, err)
	f.Close()
	t.Setenv(env.RootVariable, f.Name())

	// It should pull the root from the environment variable.
	_, diags := mustGetRoot(ctx)
	require.True(t, diags.HasError())
	require.Contains(t, diags[0].Summary, "Invalid bundle root")
}

func TestRootFromEnvIsConfigFile(t *testing.T) {
	ctx := t.Context()
	file := filepath.Join(t.TempDir(), "custom.json")
	require.NoError(t, os.WriteFile(file, []byte("{}"), 0o644))
	t.Setenv(env.RootVariable, file)

	root, diags := mustGetRoot(ctx)
	require.NoError(t, diags.Error())
	require.Equal(t, file, root)
}

func TestRootFromEnvRejectsConfigFileName(t *testing.T) {
	for _, name := range []string{"bundle[prod].json", "my bundle.yml", strings.Repeat("a", 124) + ".json"} {
		t.Run(name[:min(len(name), 20)], func(t *testing.T) {
			file := filepath.Join(t.TempDir(), name)
			require.NoError(t, os.WriteFile(file, []byte("{}"), 0o644))
			t.Setenv(env.RootVariable, file)

			_, diags := mustGetRoot(t.Context())
			require.True(t, diags.HasError())
			require.Contains(t, diags[0].Summary, "the file name must be at most 128 letters, digits")
		})
	}
}

func TestRootIfEnvIsEmpty(t *testing.T) {
	ctx := t.Context()
	dir := ""
	t.Setenv(env.RootVariable, dir)

	// It should pull the root from the environment variable.
	_, diags := mustGetRoot(ctx)
	require.True(t, diags.HasError())
	require.Contains(t, diags[0].Summary, "Invalid bundle root")
}

func TestRootLookup(t *testing.T) {
	ctx := t.Context()

	// Have to set then unset to allow the testing package to revert it to its original value.
	t.Setenv(env.RootVariable, "")
	os.Unsetenv(env.RootVariable)

	t.Chdir(t.TempDir())

	// Resolve to canonical path for comparison below. This is needed because
	// os.Getwd may return a path with symlinks (macOS) or 8.3 short names
	// (Windows) after a relative chdir.
	root, err := os.Getwd()
	require.NoError(t, err)
	root, err = filepath.EvalSymlinks(root)
	require.NoError(t, err)

	// Create databricks.yml file.
	f, err := os.Create(config.FileNames[0])
	require.NoError(t, err)
	defer f.Close()

	// Create directory tree.
	err = os.MkdirAll("./a/b/c", 0o755)
	require.NoError(t, err)

	// It should find the project root from $PWD.
	t.Chdir("./a/b/c")
	foundRoot, diags := mustGetRoot(ctx)
	require.NoError(t, diags.Error())
	foundRoot, err = filepath.EvalSymlinks(foundRoot)
	require.NoError(t, err)
	require.Equal(t, root, foundRoot)
}

func TestRootLookupError(t *testing.T) {
	ctx := t.Context()

	// Have to set then unset to allow the testing package to revert it to its original value.
	t.Setenv(env.RootVariable, "")
	os.Unsetenv(env.RootVariable)

	// It can't find a project root from a temporary directory.
	t.Chdir(t.TempDir())
	_, diags := mustGetRoot(ctx)
	require.True(t, diags.HasError())
	require.Contains(t, diags[0].Summary, "Unable to locate the bundle root")
}
