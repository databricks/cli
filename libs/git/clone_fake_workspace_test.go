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

	// A stand-in git that records the environment it gets.
	bin := t.TempDir()
	envFile := filepath.Join(t.TempDir(), "env")
	script := "#!/bin/sh\nexport -p > " + envFile + "\n"
	require.NoError(t, os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755))
	t.Setenv("PATH", bin)
	t.Setenv("DATABRICKS_HOST", "https://my-workspace.test")
	t.Setenv("DATABRICKS_TOKEN", "real-token")

	ctx := env.Set(t.Context(), fakeworkspace.EnvVar, "")
	require.NoError(t, Clone(ctx, "https://example.test/repo.git", "", t.TempDir()))

	got, err := os.ReadFile(envFile)
	require.NoError(t, err)
	assert.NotContains(t, string(got), "real-token")
	assert.NotContains(t, string(got), "my-workspace.test")
	assert.Contains(t, string(got), fakeworkspace.EnvVar+"=")
}
