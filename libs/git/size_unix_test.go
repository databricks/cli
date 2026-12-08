//go:build unix

package git

import (
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/databricks/cli/libs/vfs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Opening a FIFO for reading blocks until a writer opens it, which no context
// can interrupt.
func TestFetchRepositorySizeIndexIsNotARegularFile(t *testing.T) {
	root := t.TempDir()
	gitDir := filepath.Join(root, ".git")
	writePack(t, gitDir, "pack-1.pack", 10)
	require.NoError(t, syscall.Mkfifo(filepath.Join(gitDir, "index"), 0o644))

	type result struct {
		size RepositorySize
		err  error
	}
	resc := make(chan result, 1)
	go func() {
		size, err := FetchRepositorySize(testContext(t), vfs.MustNew(root))
		resc <- result{size, err}
	}()

	select {
	case res := <-resc:
		assert.ErrorContains(t, res.err, "git index is not a regular file")
		assert.Nil(t, res.size.TrackedFileCount)
		require.NotNil(t, res.size.PackSizeBytes)
		assert.Equal(t, int64(10), *res.size.PackSizeBytes)
	case <-time.After(10 * time.Second):
		t.Fatal("FetchRepositorySize blocked on a FIFO index")
	}
}
