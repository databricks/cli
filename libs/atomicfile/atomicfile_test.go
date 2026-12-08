package atomicfile

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWriteCreateOnlyConcurrent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "owner")
	results := make(chan error, 16)
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Go(func() {
			results <- Write(path, []byte(fmt.Sprintf("complete owner %02d\n", i)), 0o600, CreateOnly())
		})
	}
	wg.Wait()
	close(results)
	winners := 0
	for err := range results {
		if err == nil {
			winners++
		} else {
			assert.ErrorIs(t, err, os.ErrExist)
		}
	}
	assert.Equal(t, 1, winners)
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Regexp(t, `^complete owner \d{2}\n$`, string(data))
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Len(t, entries, 1)
}

func TestWriteCreatesFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "out.json")

	require.NoError(t, Write(path, []byte("hello"), 0o600))

	got, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "hello", string(got))
}

func TestWriteUsesGivenMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not honor unix file modes")
	}
	path := filepath.Join(t.TempDir(), "out")

	require.NoError(t, Write(path, []byte("x"), 0o644))

	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o644), info.Mode().Perm())
}

func TestWriteDoesNotPreserveReplacedMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not honor unix file modes")
	}
	path := filepath.Join(t.TempDir(), "out")
	require.NoError(t, os.WriteFile(path, []byte("old"), 0o600))

	// Replacing a 0600 file with perm 0644 yields 0644, not the old mode.
	require.NoError(t, Write(path, []byte("new"), 0o644))

	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o644), info.Mode().Perm())
}

func TestWriteOverwrites(t *testing.T) {
	path := filepath.Join(t.TempDir(), "out")
	require.NoError(t, os.WriteFile(path, []byte("old contents"), 0o600))

	require.NoError(t, Write(path, []byte("new"), 0o600))

	got, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "new", string(got))
}

func TestWriteLeavesNoTempFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "out")

	require.NoError(t, Write(path, []byte("x"), 0o600))

	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "out", entries[0].Name())
}

func TestWriteMissingDir(t *testing.T) {
	path := filepath.Join(t.TempDir(), "no-such-dir", "out")

	err := Write(path, []byte("x"), 0o600)
	require.Error(t, err)

	// The failure must not leave the target behind.
	_, statErr := os.Stat(path)
	assert.ErrorIs(t, statErr, os.ErrNotExist)
}

func TestWriteMkDirCreatesParents(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a", "b", "out")

	require.NoError(t, Write(path, []byte("x"), 0o600, MkDir(0o700)))

	got, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "x", string(got))

	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Dir(path))
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o700), info.Mode().Perm())
	}
}

// MkDir wraps os.MkdirAll, which is a no-op on a directory that already exists
// and never changes its mode. These two cases pin that down: whether the
// requested mode matches the existing directory or not, the directory keeps the
// mode it already had and the write still succeeds.
func TestWriteMkDirExistingDirSameMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not honor unix directory modes")
	}
	dir := t.TempDir()
	require.NoError(t, os.Chmod(dir, 0o700))
	path := filepath.Join(dir, "out")

	require.NoError(t, Write(path, []byte("x"), 0o600, MkDir(0o700)))

	got, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "x", string(got))

	info, err := os.Stat(dir)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o700), info.Mode().Perm())
}

func TestWriteMkDirExistingDirDifferentMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not honor unix directory modes")
	}
	dir := t.TempDir()
	require.NoError(t, os.Chmod(dir, 0o700))
	path := filepath.Join(dir, "out")

	// Ask for 0o755 even though the directory already exists at 0o700.
	require.NoError(t, Write(path, []byte("x"), 0o600, MkDir(0o755)))

	got, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "x", string(got))

	// The existing directory keeps 0o700; MkDir does not widen it to 0o755.
	info, err := os.Stat(dir)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o700), info.Mode().Perm())
}
