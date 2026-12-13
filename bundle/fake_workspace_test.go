package bundle

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/bundle/env"
	libsenv "github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/fakeworkspace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func loadFakeWorkspaceTestBundle(t *testing.T) (context.Context, *Bundle) {
	projectDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(projectDir, "databricks.yml"), nil, 0o600))

	ctx := libsenv.Set(t.Context(), env.TempDirVariable, "")
	b, err := Load(ctx, projectDir)
	require.NoError(t, err)
	b.Config.Bundle.Target = "dev"
	return ctx, b
}

func newTestSession(root string) *fakeworkspace.Session {
	return &fakeworkspace.Session{
		Mode:     fakeworkspace.Mode{Enabled: true, Name: fakeworkspace.InternalName},
		Identity: fakeworkspace.Identity{Host: "https://my-workspace.cloud.databricks.com"},
		Root:     root,
	}
}

func TestFakeWorkspaceLocalStateDir(t *testing.T) {
	ctx, b := loadFakeWorkspaceTestBundle(t)
	ctx = libsenv.Set(ctx, fakeworkspace.EnvVar, "")
	s := newTestSession(b.BundleRootPath)
	b.SetFakeWorkspace(s)

	want := filepath.Join(b.BundleRootPath, ".databricks", "fake-workspace", "internal", "my-workspace.cloud.databricks.com", "bundle", "dev")
	assert.Equal(t, want, b.GetLocalStateDir(ctx))
	assert.Equal(t, filepath.Join(want, "snapshots"), b.GetLocalStateDir(ctx, "snapshots"))

	dir, err := b.LocalStateDir(ctx)
	require.NoError(t, err)
	assert.Equal(t, want, dir)

	internal, err := b.InternalDir(ctx)
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(want, InternalDirName), internal)

	_, direct := b.StateFilenameDirect(ctx)
	assert.Equal(t, filepath.ToSlash(filepath.Join(want, ResourcesFilename)), direct)
	_, tf := b.StateFilenameTerraform(ctx)
	assert.Equal(t, filepath.ToSlash(filepath.Join(want, "terraform", TerraformStateFilename)), tf)

	// Nothing is created under the real local state.
	_, err = os.Stat(filepath.Join(b.BundleRootPath, ".databricks", "bundle"))
	assert.ErrorIs(t, err, os.ErrNotExist)
}

func TestFakeWorkspaceLocalStateDirIgnoresBundleTmp(t *testing.T) {
	ctx, b := loadFakeWorkspaceTestBundle(t)
	tmp := t.TempDir()
	ctx = libsenv.Set(ctx, env.TempDirVariable, tmp)

	// Real mode uses DATABRICKS_BUNDLE_TMP.
	assert.Equal(t, filepath.Join(tmp, "dev"), b.GetLocalStateDir(ctx))

	// Fake mode keeps its state next to the fake's world.
	ctx = libsenv.Set(ctx, fakeworkspace.EnvVar, "internal")
	s := newTestSession(b.BundleRootPath)
	b.SetFakeWorkspace(s)
	assert.Equal(t, s.BundleStateDir("dev"), b.GetLocalStateDir(ctx))

	// The real directory stays reachable for seeding, in both cases.
	assert.Equal(t, filepath.Join(tmp, "dev", "resources.json"), b.RealLocalStateDir(ctx, "resources.json"))
	ctx = libsenv.Set(ctx, env.TempDirVariable, "")
	assert.Equal(t, filepath.Join(b.BundleRootPath, ".databricks", "bundle", "dev"), b.RealLocalStateDir(ctx))
}

func TestFakeWorkspaceLocalStateDirWithoutSessionPanics(t *testing.T) {
	ctx, b := loadFakeWorkspaceTestBundle(t)
	ctx = libsenv.Set(ctx, fakeworkspace.EnvVar, "")

	// A client that does not open a fake: the directory must not fall back to the real one.
	b.SetWorkpaceClient(nil)
	assert.PanicsWithValue(t, `fake workspace mode: the local state of target "dev" was requested before the fake workspace was opened`, func() {
		b.GetLocalStateDir(ctx)
	})
}

func TestRealModeIgnoresFakeWorkspaceSession(t *testing.T) {
	ctx, b := loadFakeWorkspaceTestBundle(t)

	// The mode comes from the environment: a session alone does not move the state.
	b.SetFakeWorkspace(newTestSession(b.BundleRootPath))
	assert.Equal(t, filepath.Join(b.BundleRootPath, ".databricks", "bundle", "dev"), b.GetLocalStateDir(ctx))
}

func TestRealLocalStateRoots(t *testing.T) {
	ctx, b := loadFakeWorkspaceTestBundle(t)
	assert.Equal(t, []string{filepath.Join(b.BundleRootPath, ".databricks", "bundle")}, b.RealLocalStateRoots(ctx))

	ctx = libsenv.Set(ctx, env.TempDirVariable, "/tmp/state")
	assert.Equal(t, []string{filepath.Join(b.BundleRootPath, ".databricks", "bundle"), "/tmp/state"}, b.RealLocalStateRoots(ctx))
}

func TestUserFingerprintJSON(t *testing.T) {
	// The cache key is a hash of this JSON. Outside fake workspace mode it is what it was before
	// the field existed, so existing cache entries stay valid.
	buf, err := json.Marshal(UserFingerprint{Host: "h", AuthHeader: "a"})
	require.NoError(t, err)
	assert.JSONEq(t, `{"host":"h","auth_header":"a"}`, string(buf))
	assert.NotContains(t, string(buf), "fake_workspace")

	buf, err = json.Marshal(UserFingerprint{Host: "h", AuthHeader: "a", FakeWorkspace: "/b/.databricks/fake-workspace/internal/h"})
	require.NoError(t, err)
	assert.Contains(t, string(buf), "fake_workspace")
}

func TestFakeWorkspaceLocalStateDirRejectsEscapingTarget(t *testing.T) {
	ctx, b := loadFakeWorkspaceTestBundle(t)
	ctx = libsenv.Set(ctx, fakeworkspace.EnvVar, "")
	b.SetFakeWorkspace(newTestSession(b.BundleRootPath))

	for _, target := range []string{"../../../../bundle/dev", "..", "."} {
		b.Config.Bundle.Target = target
		assert.Panics(t, func() { b.GetLocalStateDir(ctx) }, target)
	}
}

func TestFakeWorkspaceLocalStateDirRejectsSharedTmp(t *testing.T) {
	ctx, b := loadFakeWorkspaceTestBundle(t)
	s := newTestSession(b.BundleRootPath)
	b.SetFakeWorkspace(s)
	ctx = libsenv.Set(ctx, fakeworkspace.EnvVar, "")

	// DATABRICKS_BUNDLE_TMP pointing at the fake's own bundle directory would make the real
	// state of "dev" the fake's.
	ctx = libsenv.Set(ctx, env.TempDirVariable, filepath.Dir(s.BundleStateDir("dev")))
	assert.Panics(t, func() { b.GetLocalStateDir(ctx) })

	ctx = libsenv.Set(ctx, env.TempDirVariable, s.Dir())
	assert.Panics(t, func() { b.GetLocalStateDir(ctx) })
}

// A relative DATABRICKS_BUNDLE_TMP inside the sync root is left out of the fake's file sync.
func TestFakeWorkspaceSyncExcludesRelativeTmp(t *testing.T) {
	ctx, b := loadFakeWorkspaceTestBundle(t)
	t.Chdir(b.BundleRootPath)
	b.SyncRootPath = b.BundleRootPath
	b.SyncRoot = b.BundleRoot
	b.WorktreeRoot = b.BundleRoot
	b.Config.Sync.Paths = []string{"."}
	b.Config.Sync.Include = []string{"cache/**"}
	writeTestFile(t, filepath.Join(b.BundleRootPath, "cache", "dev", ResourcesFilename))

	ctx = libsenv.Set(ctx, env.TempDirVariable, "cache")
	ctx = libsenv.Set(ctx, fakeworkspace.EnvVar, "")
	b.SetFakeWorkspace(newTestSession(b.BundleRootPath))
	assert.NotContains(t, syncedFiles(t, ctx, b), "cache/dev/resources.json")
}

func TestRealModeSyncExcludesUnchangedWithoutFakeDir(t *testing.T) {
	ctx, b := loadFakeWorkspaceTestBundle(t)
	b.SyncRootPath = b.BundleRootPath
	b.Config.Sync.Exclude = []string{"a"}
	// No fake directory: the user's excludes alone, so file listing walks no extra tree.
	assert.Equal(t, []string{"a"}, b.GetSyncExcludePatterns(ctx))
}

func writeTestFile(t *testing.T, path string) {
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, []byte("x"), 0o600))
}

func syncedFiles(t *testing.T, ctx context.Context, b *Bundle) []string {
	files, err := b.GetSyncFiles(ctx)
	require.NoError(t, err)
	var out []string
	for _, f := range files {
		out = append(out, f.Relative)
	}
	return out
}

// The fake's .internal directory is uploaded as the real one is, and neither mode uploads the other's
// state, even when the user includes all of .databricks.
func TestFakeWorkspaceSyncFiles(t *testing.T) {
	ctx, b := loadFakeWorkspaceTestBundle(t)
	b.SyncRootPath = b.BundleRootPath
	b.SyncRoot = b.BundleRoot
	b.WorktreeRoot = b.BundleRoot
	b.Config.Sync.Paths = []string{"."}

	s := newTestSession(b.BundleRootPath)
	fakeInternal := filepath.Join(s.BundleStateDir("dev"), InternalDirName, "wrapper.py")
	fakeWorld := filepath.Join(s.BackendDir(), "world.json")
	realInternal := filepath.Join(b.BundleRootPath, ".databricks", "bundle", "dev", InternalDirName, "wrapper.py")
	realState := filepath.Join(b.BundleRootPath, ".databricks", "bundle", "dev", ResourcesFilename)
	for _, p := range []string{fakeInternal, fakeWorld, realInternal, realState} {
		writeTestFile(t, p)
	}
	writeTestFile(t, filepath.Join(b.BundleRootPath, "src.py"))

	rel := func(p string) string {
		r, err := filepath.Rel(b.BundleRootPath, p)
		require.NoError(t, err)
		return filepath.ToSlash(r)
	}

	fakeCtx := libsenv.Set(ctx, fakeworkspace.EnvVar, "")
	b.SetFakeWorkspace(s)
	assert.ElementsMatch(t, []string{"databricks.yml", "src.py", rel(fakeInternal)}, syncedFiles(t, fakeCtx, b))
	assert.ElementsMatch(t, []string{"databricks.yml", "src.py", rel(realInternal)}, syncedFiles(t, ctx, b))

	// LocalStateDir wrote .databricks/.gitignore above.
	b.Config.Sync.Include = []string{".databricks/**"}
	assert.ElementsMatch(t, []string{"databricks.yml", "src.py", ".databricks/.gitignore", rel(fakeInternal), rel(fakeWorld)}, syncedFiles(t, fakeCtx, b))
	b.Config.Sync.Include = []string{".databricks/**"}
	assert.ElementsMatch(t, []string{"databricks.yml", "src.py", ".databricks/.gitignore", rel(realInternal), rel(realState)}, syncedFiles(t, ctx, b))
}

func TestCheckFakeLocalState(t *testing.T) {
	ctx, b := loadFakeWorkspaceTestBundle(t)
	fakeCtx := libsenv.Set(ctx, fakeworkspace.EnvVar, "")

	assert.NoError(t, b.CheckFakeLocalState(fakeCtx))

	for _, target := range []string{"..", ".", "../../x"} {
		b.Config.Bundle.Target = target
		assert.ErrorContains(t, b.CheckFakeLocalState(fakeCtx), "leads out of the fake workspace's directory", target)
		// Real mode is unchanged.
		assert.NoError(t, b.CheckFakeLocalState(ctx), target)
	}
	b.Config.Bundle.Target = "dev"

	fakeRoot := filepath.Join(b.BundleRootPath, ".databricks", fakeworkspace.StateDirName)
	for _, tmp := range []string{fakeRoot, filepath.Join(fakeRoot, "internal")} {
		tmpCtx := libsenv.Set(fakeCtx, env.TempDirVariable, tmp)
		assert.ErrorContains(t, b.CheckFakeLocalState(tmpCtx), "overlaps", tmp)
	}
	assert.NoError(t, b.CheckFakeLocalState(libsenv.Set(fakeCtx, env.TempDirVariable, t.TempDir())))

	// Next to the fake's directory is fine, unless the target's name is that directory's.
	dotDatabricks := libsenv.Set(fakeCtx, env.TempDirVariable, filepath.Join(b.BundleRootPath, ".databricks"))
	assert.NoError(t, b.CheckFakeLocalState(dotDatabricks))
	b.Config.Bundle.Target = fakeworkspace.StateDirName
	assert.ErrorContains(t, b.CheckFakeLocalState(dotDatabricks), "overlaps")

	// The same, spelled relative to the bundle root.
	t.Chdir(b.BundleRootPath)
	relative := libsenv.Set(fakeCtx, env.TempDirVariable, ".databricks")
	assert.ErrorContains(t, b.CheckFakeLocalState(relative), "overlaps")
}

// In fake workspace mode the CLI's config file is not uploaded, even inside the bundle: it holds
// credentials and the fake may be a server of its own.
func TestFakeWorkspaceSyncExcludesConfigFile(t *testing.T) {
	ctx, b := loadFakeWorkspaceTestBundle(t)
	b.SyncRootPath = b.BundleRootPath
	b.SyncRoot = b.BundleRoot
	b.WorktreeRoot = b.BundleRoot
	b.Config.Sync.Paths = []string{"."}
	cfgFile := filepath.Join(b.BundleRootPath, "profiles.cfg")
	writeTestFile(t, cfgFile)
	ctx = libsenv.Set(ctx, "DATABRICKS_CONFIG_FILE", cfgFile)

	// Real mode is unchanged: the file is bundle content like any other.
	assert.Contains(t, syncedFiles(t, ctx, b), "profiles.cfg")

	fakeCtx := libsenv.Set(ctx, fakeworkspace.EnvVar, "")
	b.SetFakeWorkspace(newTestSession(b.BundleRootPath))
	assert.NotContains(t, syncedFiles(t, fakeCtx, b), "profiles.cfg")
	assert.Contains(t, syncedFiles(t, fakeCtx, b), "databricks.yml")
}
