package testarchive

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"io"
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

	// Read the entry names instead of extracting the archive: extracted, it takes
	// about 800 MB (two Go and two Python trees), which filled the CI runner's disk
	// while the acceptance tests ran next to this test. binDir holds the same
	// trees and is no longer needed.
	require.NoError(t, os.RemoveAll(binDir))
	entries := archiveEntries(t, filepath.Join(archiveDir, "archive.tar.gz"))

	// arm64 tool binaries are bundled alongside amd64 because the serverless
	// driver's CPU architecture is chosen at runtime (see CreateArchive).
	for _, arch := range []string{"amd64", "arm64"} {
		// Go installation is a directory because it includes the
		// standard library source code along with the Go binary.
		for _, name := range []string{"go/bin/go", "uv", "jq", "ruff", "python/bin/python3.10"} {
			path := "bin/" + arch + "/" + name
			assert.True(t, entries[path], "missing from archive: %s", path)
		}
	}

	assert.True(t, entries["cli/go.mod"], "missing from archive: cli/go.mod")
	assert.True(t, entries["cli/go.sum"], "missing from archive: cli/go.sum")
}

// archiveEntries returns the names of the regular files in a tar.gz archive. It
// reads the archive to the end, so a truncated or corrupt archive fails the test.
func archiveEntries(t *testing.T, archivePath string) map[string]bool {
	f, err := os.Open(archivePath)
	require.NoError(t, err)
	defer f.Close()

	gz, err := gzip.NewReader(f)
	require.NoError(t, err)
	defer gz.Close()

	entries := map[string]bool{}
	tr := tar.NewReader(gz)
	for {
		header, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		require.NoError(t, err)
		if header.Typeflag == tar.TypeReg {
			// CreateArchive names entries with filepath.Join, so they use backslashes on Windows.
			entries[filepath.ToSlash(header.Name)] = true
		}
	}
	// The tar end marker comes before the gzip trailer; read to EOF so the CRC is checked.
	_, err = io.Copy(io.Discard, gz)
	require.NoError(t, err)
	return entries
}
