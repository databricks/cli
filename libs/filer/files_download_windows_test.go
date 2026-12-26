package filer

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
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

// With OverwriteIfExists, a file that appears at the target during the
// download and that another process holds open is written in place too.
func TestFilesClientDownloadToNewFileHeldOpenMeanwhileWritesInPlace(t *testing.T) {
	f, _ := newDownloadFiler(t)
	require.NoError(t, f.Write(t.Context(), "hello", strings.NewReader("abc")))
	dir := t.TempDir()
	local := filepath.Join(dir, "hello")
	// Another process creates the file while it downloads and keeps it open.
	var once sync.Once
	var held *os.File
	interceptPresignedGETs(f, func(*http.Request) *http.Response {
		once.Do(func() {
			if err := os.WriteFile(local, []byte("theirs"), 0o644); err != nil {
				return
			}
			held, _ = os.Open(local)
		})
		return nil
	})
	t.Cleanup(func() {
		if held != nil {
			_ = held.Close()
		}
	})

	require.NoError(t, f.DownloadTo(t.Context(), "hello", local, -1, OverwriteIfExists))
	require.NotNil(t, held, "the file was created and held open during the download")
	data, err := os.ReadFile(local)
	require.NoError(t, err)
	assert.Equal(t, "abc", string(data))
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Len(t, entries, 1, "no temp file is left behind")
}
