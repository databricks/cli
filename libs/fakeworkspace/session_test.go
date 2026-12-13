package fakeworkspace

import (
	"path/filepath"
	"testing"

	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/env"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetMode(t *testing.T) {
	testutil.CleanupEnvironment(t)
	ctx := t.Context()
	assert.Equal(t, Mode{}, GetMode(ctx))

	// Set but empty selects the built-in fake.
	assert.Equal(t, Mode{Enabled: true, Name: InternalName}, GetMode(env.Set(ctx, EnvVar, "")))
	assert.Equal(t, Mode{Enabled: true, Name: InternalName}, GetMode(env.Set(ctx, EnvVar, "internal")))
	assert.True(t, GetMode(env.Set(ctx, EnvVar, "internal")).IsInternal())

	external := GetMode(env.Set(ctx, EnvVar, "my-fake"))
	assert.Equal(t, Mode{Enabled: true, Name: "my-fake"}, external)
	assert.False(t, external.IsInternal())
	require.NoError(t, external.Validate())

	assert.Error(t, GetMode(env.Set(ctx, EnvVar, "../escape")).Validate())
}

func TestHostKey(t *testing.T) {
	assert.Equal(t, "adb-123.4.azuredatabricks.net", HostKey("https://adb-123.4.azuredatabricks.net"))
	assert.Equal(t, "adb-123.4.azuredatabricks.net", HostKey("https://ADB-123.4.azuredatabricks.net/"))
	assert.Equal(t, "127.0.0.1_8080", HostKey("http://127.0.0.1:8080"))
	assert.Equal(t, "default", HostKey(""))
}

func TestSessionDirs(t *testing.T) {
	s := &Session{
		Mode:     Mode{Enabled: true, Name: InternalName},
		Identity: Identity{Host: "https://my-workspace.cloud.databricks.com"},
		Root:     "/bundle",
	}
	dir := filepath.Join("/bundle", ".databricks", "fake-workspace", "internal", "my-workspace.cloud.databricks.com")
	assert.Equal(t, dir, s.Dir())
	assert.Equal(t, filepath.Join(dir, "world"), s.BackendDir())
	assert.Equal(t, filepath.Join(dir, "bundle", "dev"), s.BundleStateDir("dev"))
}
