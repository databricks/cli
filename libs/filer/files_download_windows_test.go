package filer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// With OverwriteIfExists, a file another process holds open without delete
// sharing can't be renamed over, so the download writes it in place, as
// LocalClient.Write does.
func TestFilesClientDownloadToOverFileHeldOpenWritesInPlace(t *testing.T) {
	f, _ := newDownloadFiler(t)
	require.NoError(t, f.Write(t.Context(), "hello", strings.NewReader("abc")))
	dir := t.TempDir()
	local := filepath.Join(dir, "hello")
	require.NoError(t, os.WriteFile(local, []byte("old contents"), 0o644))
	// os.Open shares read and write, not delete.
	held, err := os.Open(local)
	require.NoError(t, err)
	defer held.Close()
	// The held file can't be renamed over, which is the case under test.
	other := filepath.Join(t.TempDir(), "other")
	require.NoError(t, os.WriteFile(other, []byte("x"), 0o644))
	err = os.Rename(other, local)
	require.True(t, renameBlocked(err), "a rename over the held file: %v", err)

	require.NoError(t, f.DownloadTo(t.Context(), "hello", local, -1, OverwriteIfExists))
	data, err := os.ReadFile(local)
	require.NoError(t, err)
	assert.Equal(t, "abc", string(data))
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Len(t, entries, 1, "no temp file is left behind")
}
