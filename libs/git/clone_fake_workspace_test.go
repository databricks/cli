package git

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/fakeworkspace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCloneInFakeWorkspaceModeDropsCredentials(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in git is a shell script")
	}
	testutil.CleanupEnvironment(t)

	// A stand-in git that records the variables under test, one per line. printf is a shell
	// builtin, so it needs nothing on PATH.
	bin := t.TempDir()
	envFile := filepath.Join(t.TempDir(), "env")
	script := "#!/bin/sh\nprintf '%s\\n'" +
		` "HOST=$DATABRICKS_HOST"` +
		` "TOKEN=$DATABRICKS_TOKEN"` +
		` "AUTH_TYPE=$DATABRICKS_AUTH_TYPE"` +
		` "CLIENT_SECRET=$DATABRICKS_CLIENT_SECRET"` +
		` "ARM_CLIENT_SECRET=$ARM_CLIENT_SECRET"` +
		` "MODE=${` + fakeworkspace.EnvVar + `-unset}"` +
		" > " + envFile + "\n"
	require.NoError(t, os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755))
	t.Setenv("PATH", bin)
	t.Setenv("DATABRICKS_HOST", "https://my-workspace.test")
	t.Setenv("DATABRICKS_TOKEN", "real-token")
	t.Setenv("DATABRICKS_CLIENT_SECRET", "real-secret")
	t.Setenv("ARM_CLIENT_SECRET", "cloud-secret")

	ctx := env.Set(t.Context(), fakeworkspace.EnvVar, "")
	require.NoError(t, Clone(ctx, "https://example.test/repo.git", "", t.TempDir()))

	got, err := os.ReadFile(envFile)
	require.NoError(t, err)
	assert.Equal(t, "HOST="+fakeworkspace.DefaultHost+"\n"+
		"TOKEN="+fakeworkspace.DummyToken+"\n"+
		"AUTH_TYPE=pat\n"+
		"CLIENT_SECRET=\n"+
		// Cloud-generic variables are kept: builds use them for things other than Databricks.
		"ARM_CLIENT_SECRET=cloud-secret\n"+
		"MODE="+fakeworkspace.InternalName+"\n", string(got))
}
