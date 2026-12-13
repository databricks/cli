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
