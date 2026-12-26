package oldcli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/acceptance/internal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReleaseCachesPerVersion(t *testing.T) {
	cacheDir := t.TempDir()
	// A download of another version that an earlier run left in the fixture's cache.
	require.NoError(t, os.WriteFile(filepath.Join(cacheDir, "databricks"+internal.ExeSuffix), []byte("old"), 0o755))
	want := filepath.Join(cacheDir, "9.9.9", "databricks"+internal.ExeSuffix)
	require.NoError(t, os.MkdirAll(filepath.Dir(want), 0o755))
	require.NoError(t, os.WriteFile(want, []byte("new"), 0o755))

	exports, err := Release("9.9.9", "CLI_TEST").Run(t.Context(), &internal.FixtureContext{CacheDir: cacheDir})
	require.NoError(t, err)
	assert.Equal(t, []string{"CLI_TEST=" + want}, exports.Env)
}
