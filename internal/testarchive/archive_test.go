package testarchive

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/internal/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestArchive(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping test in short mode")
	}

	// Downloads from the internet, so only cloud CI (CLOUD_ENV set) runs it.
	testutil.GetEnvOrSkipTest(t, "CLOUD_ENV")

	t.Parallel()

	archiveDir := t.TempDir()
	binDir := t.TempDir()
	repoRoot := "../.."

	err := CreateArchive(archiveDir, binDir, repoRoot)
	require.NoError(t, err)

	// CreateArchive ships everything in binDir, so the downloaders must leave only
	// the tools there: no downloaded tarballs, no uv or ruff extract directories.
	for _, arch := range []string{"amd64", "arm64"} {
		entries, err := os.ReadDir(filepath.Join(binDir, arch))
		require.NoError(t, err)
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		assert.Equal(t, []string{"go", "jq", "python", "ruff", "uv"}, names, arch)
	}

	assertDir := t.TempDir()
	err = ExtractTarGz(filepath.Join(archiveDir, "archive.tar.gz"), assertDir)
	require.NoError(t, err)

	// Go installation is a directory because it includes the
	// standard library source code along with the Go binary.
	assert.FileExists(t, filepath.Join(assertDir, "bin", "amd64", "go", "bin", "go"))
	assert.FileExists(t, filepath.Join(assertDir, "bin", "amd64", "uv"))
	assert.FileExists(t, filepath.Join(assertDir, "bin", "amd64", "jq"))
	assert.FileExists(t, filepath.Join(assertDir, "bin", "amd64", "ruff"))
	assert.FileExists(t, filepath.Join(assertDir, "bin", "amd64", "python", "bin", "python3.10"))

	// arm64 tool binaries are bundled alongside amd64 because the serverless
	// driver's CPU architecture is chosen at runtime (see CreateArchive).
	assert.FileExists(t, filepath.Join(assertDir, "bin", "arm64", "go", "bin", "go"))
	assert.FileExists(t, filepath.Join(assertDir, "bin", "arm64", "uv"))
	assert.FileExists(t, filepath.Join(assertDir, "bin", "arm64", "jq"))
	assert.FileExists(t, filepath.Join(assertDir, "bin", "arm64", "ruff"))
	assert.FileExists(t, filepath.Join(assertDir, "bin", "arm64", "python", "bin", "python3.10"))

	assert.FileExists(t, filepath.Join(assertDir, "cli", "go.mod"))
	assert.FileExists(t, filepath.Join(assertDir, "cli", "go.sum"))
}
