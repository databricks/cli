package bundle

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/env"
	"github.com/stretchr/testify/assert"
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
	file, diags := FindConfigFile(ctx, true)
	require.NoError(t, diags.Error())

	// Windows temporary paths may use 8.3 short names.
	want, err := filepath.EvalSymlinks(f.Name())
	require.NoError(t, err)
	got, err := filepath.EvalSymlinks(file)
	require.NoError(t, err)
	assert.Equal(t, want, got)
}

func TestRootFromEnvDoesntExist(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	t.Setenv(env.RootVariable, filepath.Join(dir, "doesntexist"))

	// It should pull the root from the environment variable.
	_, diags := FindConfigFile(ctx, true)
	require.True(t, diags.HasError())
	require.Contains(t, diags[0].Summary, "Invalid bundle root")
}

func TestRootFromEnvUnsupportedFile(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	f, err := os.Create(filepath.Join(dir, "invalid"))
	require.NoError(t, err)
	f.Close()
	t.Setenv(env.RootVariable, f.Name())

	// It should pull the root from the environment variable.
	_, diags := FindConfigFile(ctx, true)
	require.True(t, diags.HasError())
	require.Contains(t, diags[0].Summary, "Invalid bundle root")
}

func TestRootIfEnvIsEmpty(t *testing.T) {
	ctx := t.Context()
	dir := ""
	t.Setenv(env.RootVariable, dir)

	// It should pull the root from the environment variable.
	_, diags := FindConfigFile(ctx, true)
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
	file, diags := FindConfigFile(ctx, true)
	require.NoError(t, diags.Error())
	file, err = filepath.EvalSymlinks(file)
	require.NoError(t, err)
	require.Equal(t, filepath.Join(root, config.FileNames[0]), file)
}

func TestRootLookupError(t *testing.T) {
	ctx := t.Context()

	// Have to set then unset to allow the testing package to revert it to its original value.
	t.Setenv(env.RootVariable, "")
	os.Unsetenv(env.RootVariable)

	// It can't find a project root from a temporary directory.
	t.Chdir(t.TempDir())
	_, diags := FindConfigFile(ctx, true)
	require.True(t, diags.HasError())
	require.Contains(t, diags[0].Summary, "Unable to locate the bundle root")
}

func TestRootLookupUncleanWorkingDirectory(t *testing.T) {
	root := t.TempDir()
	child := filepath.Join(root, "child")
	require.NoError(t, os.Mkdir(child, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, "databricks.yml"), nil, 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(child, "databricks.json"), []byte(`{"bundle":{"name":"child"}}`), 0o600))
	for _, tc := range []struct {
		name    string
		cwd     string
		pwd     string
		warning bool
	}{
		{
			name: "current directory alias",
			cwd:  root,
			pwd:  filepath.Dir(root) + "/./" + filepath.Base(root),
		},
		{
			name: "parent directory alias",
			cwd:  root,
			pwd:  root + "/child/..",
		},
		{
			name:    "nearer JSON warning",
			cwd:     child,
			pwd:     root + "/./child",
			warning: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(tc.cwd)
			t.Setenv("PWD", tc.pwd)
			wd, err := os.Getwd()
			require.NoError(t, err)
			if wd != tc.pwd {
				t.Skip("Getwd does not preserve PWD aliases on this platform")
			}
			path, diags := getRootWithTraversal(true)
			require.NoError(t, diags.Error())
			assert.Equal(t, filepath.Clean(root), path)
			if tc.warning {
				require.Len(t, diags, 1)
				assert.Contains(t, diags[0].Summary, "takes precedence over nearer")
			} else {
				assert.Empty(t, diags)
			}
		})
	}
}

func TestRootLookupIgnoresUnreadableJSONAncestors(t *testing.T) {
	for _, yamlRoot := range []bool{false, true} {
		t.Run(strconv.FormatBool(yamlRoot), func(t *testing.T) {
			root := t.TempDir()
			parent := filepath.Join(root, "parent")
			child := filepath.Join(parent, "child")
			require.NoError(t, os.MkdirAll(child, 0o700))
			path := filepath.Join(parent, "databricks.json")
			require.NoError(t, os.WriteFile(path, []byte(`{"bundle":{"name":"parent"}}`), 0o000))
			if _, err := os.ReadFile(path); !errors.Is(err, fs.ErrPermission) {
				t.Skip("file read permissions are not enforced")
			}
			if yamlRoot {
				require.NoError(t, os.WriteFile(filepath.Join(root, "databricks.yml"), nil, 0o600))
			}
			t.Chdir(child)
			t.Setenv(env.RootVariable, "")
			require.NoError(t, os.Unsetenv(env.RootVariable))
			file, diags := FindConfigFile(t.Context(), false)
			assert.Empty(t, diags)
			if yamlRoot {
				assert.Equal(t, filepath.Join(root, "databricks.yml"), file)
			} else {
				assert.Empty(t, file)
			}
		})
	}
}

func TestRootLookupUnreadableJSONDoesNotSelectAncestor(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "databricks.json"), []byte(`{"bundle":{"name":"parent"}}`), 0o600))
	child := filepath.Join(root, "child")
	require.NoError(t, os.Mkdir(child, 0o700))
	path := filepath.Join(child, "databricks.json")
	require.NoError(t, os.WriteFile(path, []byte(`{"bundle":{"name":"child"}}`), 0o000))
	if _, err := os.ReadFile(path); !errors.Is(err, fs.ErrPermission) {
		t.Skip("file read permissions are not enforced")
	}
	t.Chdir(child)
	t.Setenv(env.RootVariable, "")
	require.NoError(t, os.Unsetenv(env.RootVariable))
	file, diags := FindConfigFile(t.Context(), true)
	require.NoError(t, diags.Error())
	actual, err := filepath.EvalSymlinks(file)
	require.NoError(t, err)
	expected, err := filepath.EvalSymlinks(path)
	require.NoError(t, err)
	assert.Equal(t, expected, actual)
	_, diags = config.Load(file)
	assert.ErrorContains(t, diags.Error(), fs.ErrPermission.Error())
}

func TestRootLookupOptionalUnreadableJSON(t *testing.T) {
	for _, ancestor := range []bool{false, true} {
		t.Run(strconv.FormatBool(ancestor), func(t *testing.T) {
			root := t.TempDir()
			if ancestor {
				require.NoError(t, os.WriteFile(filepath.Join(root, "databricks.json"), []byte(`{"bundle":{"name":"parent"}}`), 0o600))
			}
			child := filepath.Join(root, "child")
			require.NoError(t, os.Mkdir(child, 0o700))
			path := filepath.Join(child, "databricks.json")
			require.NoError(t, os.WriteFile(path, []byte(`{"name":"ordinary job"}`), 0o000))
			if _, err := os.ReadFile(path); !errors.Is(err, fs.ErrPermission) {
				t.Skip("file read permissions are not enforced")
			}
			t.Chdir(child)
			t.Setenv(env.RootVariable, "")
			require.NoError(t, os.Unsetenv(env.RootVariable))
			file, diags := FindConfigFile(t.Context(), false)
			require.NoError(t, diags.Error())
			if ancestor {
				actual, err := filepath.EvalSymlinks(file)
				require.NoError(t, err)
				expected, err := filepath.EvalSymlinks(filepath.Join(root, "databricks.json"))
				require.NoError(t, err)
				assert.Equal(t, expected, actual)
			} else {
				assert.Empty(t, file)
			}
		})
	}
}

func TestResolveConfigFileActualCase(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "project")
	require.NoError(t, os.Mkdir(dir, 0o700))
	for _, name := range []string{"databricks.yml", "custom.JSON", "custom.YAML"} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(dir, name)
			require.NoError(t, os.WriteFile(path, nil, 0o600))
			want, err := resolveConfigFile(path)
			require.NoError(t, err)
			assert.Equal(t, name, filepath.Base(want))
			assert.Equal(t, "project", filepath.Base(filepath.Dir(want)))
			alias := filepath.Join(root, "PROJECT", strings.ToUpper(name))
			if _, err := os.Stat(alias); err != nil {
				t.Skip("filesystem is case sensitive")
			}
			got, err := resolveConfigFile(alias)
			require.NoError(t, err)
			assert.Equal(t, want, got)
		})
	}

	want, err := resolveConfigFile(filepath.Join(dir, "databricks.yml"))
	require.NoError(t, err)
	got, err := resolveConfigFile(dir)
	require.NoError(t, err)
	assert.Equal(t, want, got)
}

func TestResolveConfigFilePreservesSymlinks(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "project")
	require.NoError(t, os.Mkdir(dir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "source.yaml"), nil, 0o600))
	link := filepath.Join(root, "linked")
	if err := os.Symlink(dir, link); err != nil {
		t.Skipf("cannot create symlink: %v", err)
	}
	path := filepath.Join(link, "custom.yml")
	require.NoError(t, os.Symlink(filepath.Join(dir, "source.yaml"), path))
	got, err := resolveConfigFile(path)
	require.NoError(t, err)
	assert.Equal(t, "custom.yml", filepath.Base(got))
	assert.Equal(t, "linked", filepath.Base(filepath.Dir(got)))
}

func TestResolveConfigFilePreservesDistinctCase(t *testing.T) {
	root := t.TempDir()
	lower := filepath.Join(root, "custom.json")
	upper := filepath.Join(root, "CUSTOM.JSON")
	require.NoError(t, os.WriteFile(lower, nil, 0o600))
	if _, err := os.Stat(upper); err == nil {
		t.Skip("filesystem is case insensitive")
	}
	require.NoError(t, os.WriteFile(upper, nil, 0o600))
	for _, path := range []string{lower, upper} {
		got, err := resolveConfigFile(path)
		require.NoError(t, err)
		assert.Equal(t, filepath.Base(path), filepath.Base(got))
	}
}

func TestResolveConfigFileThroughUnlistableAncestor(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "private")
	root := filepath.Join(parent, "project")
	require.NoError(t, os.MkdirAll(root, 0o700))
	path := filepath.Join(root, "databricks.yml")
	require.NoError(t, os.WriteFile(path, nil, 0o600))
	require.NoError(t, os.Chmod(parent, 0o111))
	t.Cleanup(func() { require.NoError(t, os.Chmod(parent, 0o700)) })
	if _, err := os.ReadDir(parent); !errors.Is(err, fs.ErrPermission) {
		t.Skip("directory read permissions are not enforced")
	}
	for _, selected := range []string{root, path} {
		got, err := resolveConfigFile(selected)
		require.NoError(t, err)
		assert.Equal(t, path, got)
	}
	t.Chdir(root)
	t.Setenv(env.RootVariable, "")
	require.NoError(t, os.Unsetenv(env.RootVariable))
	got, diags := FindConfigFile(t.Context(), true)
	require.NoError(t, diags.Error())
	assert.Equal(t, path, got)
}
