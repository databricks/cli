package bundle

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/env"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Test wrapper functions to make MustLoad/TryLoad tests more readable

// mustLoad calls MustLoad and returns the bundle and collected diagnostics
func mustLoad(t *testing.T) (*Bundle, []diag.Diagnostic) {
	ctx := logdiag.InitContext(t.Context())
	logdiag.SetCollect(ctx, true)
	b := MustLoad(ctx)
	diags := logdiag.FlushCollected(ctx)
	return b, diags
}

// tryLoad calls TryLoad and returns the bundle and collected diagnostics
func tryLoad(t *testing.T) (*Bundle, []diag.Diagnostic) {
	ctx := logdiag.InitContext(t.Context())
	logdiag.SetCollect(ctx, true)
	b := TryLoad(ctx)
	diags := logdiag.FlushCollected(ctx)
	return b, diags
}

func TestLoadNotExists(t *testing.T) {
	b, err := Load(t.Context(), "/doesntexist")
	assert.ErrorContains(t, err, "databricks.yml not found")
	assert.Nil(t, b)
}

func TestLoadExists(t *testing.T) {
	b, err := Load(t.Context(), "./tests/basic")
	assert.NoError(t, err)
	assert.NotNil(t, b)
}

func TestBundleLocalStateDir(t *testing.T) {
	ctx := t.Context()
	projectDir := t.TempDir()
	f1, err := os.Create(filepath.Join(projectDir, "databricks.yml"))
	require.NoError(t, err)
	f1.Close()

	bundle, err := Load(ctx, projectDir)
	require.NoError(t, err)

	// Artificially set target.
	// This is otherwise done by [mutators.SelectTarget].
	bundle.Config.Bundle.Target = "default"

	// unset env variable in case it's set
	t.Setenv("DATABRICKS_BUNDLE_TMP", "")

	cacheDir, err := bundle.LocalStateDir(ctx)

	// format is <CWD>/.databricks/bundle/<target>
	assert.NoError(t, err)
	assert.Equal(t, filepath.Join(projectDir, ".databricks", "bundle", "default"), cacheDir)
}

func TestLoadSelectedConfigFile(t *testing.T) {
	ctx := t.Context()
	t.Setenv("DATABRICKS_BUNDLE_TMP", "")

	for _, tc := range []struct {
		desc     string
		files    []string
		load     string
		selected bool
		cacheDir string
	}{
		// The file the directory alone loads behaves as the directory.
		{desc: "conventional file", files: []string{"databricks.yml", "custom.json"}, load: "databricks.yml", cacheDir: "bundle"},
		{desc: "file next to databricks.yml", files: []string{"databricks.yml", "custom.json"}, load: "custom.json", selected: true, cacheDir: "bundle-custom.json"},
		{desc: "file without a conventional root", files: []string{"custom.json"}, load: "custom.json", selected: true, cacheDir: "bundle-custom.json"},
		// The directory alone loads nothing here, since it has two conventional roots.
		{desc: "one of two conventional roots", files: []string{"databricks.yml", "bundle.yml"}, load: "databricks.yml", selected: true, cacheDir: "bundle-databricks.yml"},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			projectDir := t.TempDir()
			for _, name := range tc.files {
				require.NoError(t, os.WriteFile(filepath.Join(projectDir, name), nil, 0o644))
			}
			path := filepath.Join(projectDir, tc.load)

			b, err := Load(ctx, path)
			require.NoError(t, err)
			assert.Equal(t, projectDir, b.BundleRootPath)
			if tc.selected {
				assert.Equal(t, path, b.SelectedConfigFile)
			} else {
				assert.Empty(t, b.SelectedConfigFile)
			}

			configFile, err := b.RootConfigFile()
			require.NoError(t, err)
			assert.Equal(t, path, configFile)

			b.Config.Bundle.Target = "default"
			assert.Equal(t, filepath.Join(projectDir, ".databricks", tc.cacheDir, "default"), b.GetLocalStateDir(ctx))
		})
	}
}

func TestLoadAliasOfConventionalFile(t *testing.T) {
	ctx := t.Context()
	projectDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(projectDir, "databricks.yml"), nil, 0o644))
	if err := os.Symlink("databricks.yml", filepath.Join(projectDir, "link.yml")); err != nil {
		t.Skipf("cannot create a symlink: %s", err)
	}

	b, err := Load(ctx, filepath.Join(projectDir, "link.yml"))
	require.NoError(t, err)
	assert.Empty(t, b.SelectedConfigFile)
	assert.Equal(t, "bundle", b.CacheDirName())
}

func TestLoadSelectedConfigFileThroughLinkAndParent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows resolves .. before links")
	}
	ctx := t.Context()
	projectDir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(projectDir, "real", "sub"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(projectDir, "real", "custom.json"), nil, 0o644))
	// The file a text-only cleaning of link/../custom.json names.
	require.NoError(t, os.WriteFile(filepath.Join(projectDir, "custom.json"), nil, 0o644))
	require.NoError(t, os.Symlink(filepath.Join(projectDir, "real", "sub"), filepath.Join(projectDir, "link")))

	// Not filepath.Join, which would clean link/.. away as text.
	b, err := Load(ctx, projectDir+"/link/../custom.json")
	require.NoError(t, err)
	want, err := filepath.EvalSymlinks(filepath.Join(projectDir, "real"))
	require.NoError(t, err)
	assert.Equal(t, want, b.BundleRootPath)
	assert.Equal(t, filepath.Join(want, "custom.json"), b.SelectedConfigFile)
}

func TestSelectedFileName(t *testing.T) {
	ctx := t.Context()
	assert.Equal(t, "custom.json", SelectedFileName(ctx, &Bundle{SelectedConfigFile: filepath.Join("dir", "custom.json")}))
	assert.Empty(t, SelectedFileName(ctx, &Bundle{SelectedConfigFile: filepath.Join("dir", "databricks.yml")}))
	assert.Empty(t, SelectedFileName(ctx, &Bundle{}))
	t.Setenv(env.RootVariable, filepath.Join("dir", "custom.json"))
	assert.Equal(t, "custom.json", SelectedFileName(t.Context(), nil))
}

func TestBundleLocalStateDirOverride(t *testing.T) {
	ctx := t.Context()
	projectDir := t.TempDir()
	bundleTmpDir := t.TempDir()
	f1, err := os.Create(filepath.Join(projectDir, "databricks.yml"))
	require.NoError(t, err)
	f1.Close()

	bundle, err := Load(ctx, projectDir)
	require.NoError(t, err)

	// Artificially set target.
	// This is otherwise done by [mutators.SelectTarget].
	bundle.Config.Bundle.Target = "default"

	// now we expect to use 'bundleTmpDir' instead of CWD/.databricks/bundle
	t.Setenv("DATABRICKS_BUNDLE_TMP", bundleTmpDir)

	cacheDir, err := bundle.LocalStateDir(ctx)

	// format is <DATABRICKS_BUNDLE_TMP>/<target>
	assert.NoError(t, err)
	assert.Equal(t, filepath.Join(bundleTmpDir, "default"), cacheDir)
}

func TestSelectedConfigFileLocalStateDirOverride(t *testing.T) {
	ctx := t.Context()
	projectDir := t.TempDir()
	otherDir := t.TempDir()
	bundleTmpDir := t.TempDir()
	for _, path := range []string{
		filepath.Join(projectDir, "databricks.yml"),
		filepath.Join(projectDir, "custom.json"),
		filepath.Join(projectDir, "other.json"),
		filepath.Join(otherDir, "custom.json"),
	} {
		require.NoError(t, os.WriteFile(path, nil, 0o644))
	}
	t.Setenv("DATABRICKS_BUNDLE_TMP", bundleTmpDir)
	stateDir := func(path string) string {
		b, err := Load(ctx, path)
		require.NoError(t, err)
		b.Config.Bundle.Target = "default"
		return b.GetLocalStateDir(ctx)
	}

	assert.Equal(t, filepath.Join(bundleTmpDir, "default"), stateDir(filepath.Join(projectDir, "databricks.yml")))
	custom := stateDir(filepath.Join(projectDir, "custom.json"))
	assert.Equal(t, bundleTmpDir, filepath.Dir(filepath.Dir(custom)))
	assert.True(t, strings.HasPrefix(filepath.Base(filepath.Dir(custom)), "bundle-custom.json-"), custom)
	assert.NotEqual(t, custom, stateDir(filepath.Join(projectDir, "other.json")))
	assert.NotEqual(t, custom, stateDir(filepath.Join(otherDir, "custom.json")))
	t.Chdir(projectDir)
	assert.Equal(t, custom, stateDir("custom.json"))
}

func TestBundleMustLoadSuccess(t *testing.T) {
	t.Setenv(env.RootVariable, "./tests/basic")
	b, diags := mustLoad(t)
	require.NotNil(t, b)
	assert.Empty(t, diags, "expected no diagnostics")
	assert.Equal(t, "tests/basic", filepath.ToSlash(b.BundleRootPath))
}

func TestBundleMustLoadFailureWithEnv(t *testing.T) {
	t.Setenv(env.RootVariable, "./tests/doesntexist")
	b, diags := mustLoad(t)
	require.Nil(t, b)
	require.Len(t, diags, 1, "expected diagnostics")
	assert.Contains(t, diags[0].Summary, "Invalid bundle root")
	assert.Equal(t, diag.Error, diags[0].Severity)
}

func TestBundleMustLoadFailureIfNotFound(t *testing.T) {
	t.Chdir(t.TempDir())
	b, diags := mustLoad(t)
	require.Nil(t, b)
	require.Len(t, diags, 1, "expected diagnostics")
	assert.Contains(t, diags[0].Summary, "Unable to locate the bundle root")
	assert.Equal(t, diag.Error, diags[0].Severity)
}

func TestBundleTryLoadSuccess(t *testing.T) {
	t.Setenv(env.RootVariable, "./tests/basic")
	b, diags := tryLoad(t)
	require.NotNil(t, b)
	assert.Empty(t, diags, "expected no diagnostics")
	assert.Equal(t, "tests/basic", filepath.ToSlash(b.BundleRootPath))
}

func TestBundleTryLoadFailureWithEnv(t *testing.T) {
	t.Setenv(env.RootVariable, "./tests/doesntexist")
	b, diags := tryLoad(t)
	require.Nil(t, b)
	require.Len(t, diags, 1, "expected diagnostics")
	assert.Contains(t, diags[0].Summary, "Invalid bundle root")
	assert.Equal(t, diag.Error, diags[0].Severity)
}

func TestBundleTryLoadOkIfNotFound(t *testing.T) {
	t.Chdir(t.TempDir())
	b, diags := tryLoad(t)
	assert.Nil(t, b)
	assert.Empty(t, diags, "expected no diagnostics")
}

func TestBundleGetResourceConfigJobsPointer(t *testing.T) {
	rootCfg := config.Root{
		Resources: config.Resources{
			Jobs: map[string]*resources.Job{
				"my_job": {
					// Empty job config is sufficient for this test.
				},
			},
		},
	}

	// Initialize the dynamic representation so GetResourceConfig can query it.
	require.NoError(t, rootCfg.Mutate(func(v dyn.Value) (dyn.Value, error) { return v, nil }))

	b := &Bundle{Config: rootCfg}

	res, err := b.Config.GetResourceConfig("resources.jobs.my_job")
	require.NoError(t, err, "expected to find jobs.my_job in config")

	_, isJob := res.(*resources.Job)
	assert.True(t, isJob, "expected *resources.Job, got %T", res)

	res, err = b.Config.GetResourceConfig("resources.jobs.not_found")
	require.NoError(t, err)
	require.Nil(t, res)

	res, err = b.Config.GetResourceConfig("resources.not_found.my_job")
	require.EqualError(t, err, "no such resource type in the config: \"not_found\"")
	require.Nil(t, res)
}

func TestClearWorkspaceClient(t *testing.T) {
	ctx := t.Context()

	// First attempt: profile "profile-A" doesn't exist → error mentions "profile-A".
	b := &Bundle{}
	b.Config.Workspace.Host = "https://nonexistent.example.com"
	b.Config.Workspace.Profile = "profile-A"

	_, err1 := b.WorkspaceClientE(ctx)
	require.Error(t, err1)
	assert.Contains(t, err1.Error(), "profile-A")

	// Without retry, second call returns the same cached error (same object).
	_, err1b := b.WorkspaceClientE(ctx)
	assert.Same(t, err1, err1b, "expected same cached error without retry")

	// After retry, change the profile to "profile-B" and call again.
	// If retry didn't re-execute, the error would still mention "profile-A".
	b.ClearWorkspaceClient(ctx)
	b.Config.Workspace.Profile = "profile-B"

	_, err2 := b.WorkspaceClientE(ctx)
	require.Error(t, err2)
	assert.Contains(t, err2.Error(), "profile-B", "expected re-execution to pick up new profile")
	assert.NotContains(t, err2.Error(), "profile-A", "stale cached error should not appear")
}

func TestBundleSyncMode(t *testing.T) {
	enabled := true
	disabled := false

	tests := []struct {
		name         string
		syncMode     config.SyncMode
		sourceLinked *bool
		immutable    bool
		expected     config.SyncMode
	}{
		{name: "nothing set", expected: ""},
		{name: "sync_mode", syncMode: config.SyncModeInPlace, expected: config.SyncModeInPlace},
		{name: "deprecated source_linked_deployment enabled", sourceLinked: &enabled, expected: config.SyncModeInPlace},
		{name: "deprecated source_linked_deployment disabled", sourceLinked: &disabled, expected: config.SyncModeOverwrite},
		{name: "deprecated immutable_folder", immutable: true, expected: config.SyncModeImmutable},
		{name: "deprecated immutable_folder over source_linked_deployment", sourceLinked: &enabled, immutable: true, expected: config.SyncModeImmutable},
		{name: "sync_mode over deprecated settings", syncMode: config.SyncModeOverwrite, sourceLinked: &enabled, immutable: true, expected: config.SyncModeOverwrite},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := &Bundle{Config: config.Root{
				Workspace:    config.Workspace{SyncMode: tt.syncMode},
				Presets:      config.Presets{SourceLinkedDeployment: tt.sourceLinked},
				Experimental: &config.Experimental{ImmutableFolder: new(tt.immutable)},
			}}
			assert.Equal(t, tt.expected, b.SyncMode())
			assert.Equal(t, tt.expected == config.SyncModeImmutable, b.IsImmutableFolder())
			assert.Equal(t, tt.expected == config.SyncModeInPlace, b.IsSourceLinkedDeployment())
		})
	}
}
