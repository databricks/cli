package phases

import (
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/dbr"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/git"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/databricks/cli/libs/vfs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// gitRepoSizeContext isolates the global git config and sets whether the CLI
// runs on a Databricks cluster.
func gitRepoSizeContext(t *testing.T, onRuntime bool) context.Context {
	ctx := env.WithUserHomeDir(t.Context(), t.TempDir())
	ctx = env.Set(ctx, "XDG_CONFIG_HOME", "")
	return dbr.MockRuntime(ctx, dbr.Environment{IsDbr: onRuntime})
}

// gitRepoSizeBundle returns a bundle in a repository with 1,500 tracked files
// and a 20 MiB pack. Without withRepo the .git directory is empty.
func gitRepoSizeBundle(t *testing.T, withRepo bool) *bundle.Bundle {
	root := t.TempDir()
	gitDir := filepath.Join(root, ".git")
	require.NoError(t, os.MkdirAll(gitDir, 0o755))
	if withRepo {
		require.NoError(t, os.MkdirAll(filepath.Join(gitDir, "objects", "pack"), 0o755))
		index := make([]byte, 12)
		copy(index, "DIRC")
		binary.BigEndian.PutUint32(index[4:8], 2)
		binary.BigEndian.PutUint32(index[8:12], 1_500)
		require.NoError(t, os.WriteFile(filepath.Join(gitDir, "index"), index, 0o644))
		require.NoError(t, os.WriteFile(filepath.Join(gitDir, "objects", "pack", "pack-1.pack"), make([]byte, 20<<20), 0o644))
	}
	inGitRepo := true
	return &bundle.Bundle{
		WorktreeRoot: vfs.MustNew(root),
		SyncRootPath: root,
		InGitRepo:    &inGitRepo,
	}
}

func TestBundleGitRepoSize(t *testing.T) {
	got := bundleGitRepoSize(gitRepoSizeContext(t, false), gitRepoSizeBundle(t, true))
	assert.Equal(t, &protos.BundleGitRepoSize{
		TrackedFileCount: protos.GitTrackedFileCount1KTo5K,
		PackSize:         protos.GitPackSize10MBTo100MB,
	}, got)
}

func TestBundleGitRepoSizeSkipped(t *testing.T) {
	notInRepo := false

	tests := []struct {
		name      string
		onRuntime bool
		edit      func(b *bundle.Bundle)
		withRepo  bool
	}{
		{
			name:     "git detection did not run",
			edit:     func(b *bundle.Bundle) { b.InGitRepo = nil },
			withRepo: true,
		},
		{
			name:     "not in a git repository",
			edit:     func(b *bundle.Bundle) { b.InGitRepo = &notInRepo },
			withRepo: true,
		},
		{
			// The workspace already knows the size of a Databricks Git folder.
			name:      "deployed from a workspace folder",
			onRuntime: true,
			edit:      func(b *bundle.Bundle) { b.SyncRootPath = "/Workspace/Users/someone@example.com/repo" },
			withRepo:  true,
		},
		{
			name: "nothing readable",
			edit: func(b *bundle.Bundle) {},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := gitRepoSizeBundle(t, tt.withRepo)
			tt.edit(b)
			assert.Nil(t, bundleGitRepoSize(gitRepoSizeContext(t, tt.onRuntime), b))
		})
	}
}

func TestReadGitRepoSizeReturnsResult(t *testing.T) {
	count := int64(7)
	read := func(context.Context, vfs.Path) (git.RepositorySize, error) {
		return git.RepositorySize{TrackedFileCount: &count}, nil
	}

	size, ok := readGitRepoSize(t.Context(), vfs.MustNew(t.TempDir()), read)
	require.True(t, ok)
	assert.Equal(t, git.RepositorySize{TrackedFileCount: &count}, size)
}

func TestReadGitRepoSizeKeepsPartialResultOnError(t *testing.T) {
	count := int64(7)
	read := func(context.Context, vfs.Path) (git.RepositorySize, error) {
		return git.RepositorySize{TrackedFileCount: &count}, errors.New("objects unreadable")
	}

	size, ok := readGitRepoSize(t.Context(), vfs.MustNew(t.TempDir()), read)
	require.True(t, ok)
	assert.Equal(t, git.RepositorySize{TrackedFileCount: &count}, size)
}

func TestReadGitRepoSizePassesOnPanic(t *testing.T) {
	// A panic in the reader reaches the caller, where the CLI reports it.
	read := func(context.Context, vfs.Path) (git.RepositorySize, error) {
		panic("boom")
	}

	assert.PanicsWithValue(t, "boom", func() {
		readGitRepoSize(t.Context(), vfs.MustNew(t.TempDir()), read)
	})
}

func TestReadGitRepoSizeKeepsPartialResultAfterBudget(t *testing.T) {
	root := vfs.MustNew(t.TempDir())
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), gitRepoSizeTimeout)
		defer cancel()

		// The budget runs out while the reader sizes the object store. It stops
		// and returns the file count it already has.
		count := int64(7)
		read := func(ctx context.Context, _ vfs.Path) (git.RepositorySize, error) {
			<-ctx.Done()
			return git.RepositorySize{TrackedFileCount: &count}, ctx.Err()
		}

		start := time.Now()
		size, ok := readGitRepoSize(ctx, root, read)
		require.True(t, ok)
		assert.Equal(t, git.RepositorySize{TrackedFileCount: &count}, size)
		assert.Equal(t, gitRepoSizeTimeout, time.Since(start))
	})
}

func TestReadGitRepoSizeAbandonsBlockedRead(t *testing.T) {
	root := vfs.MustNew(t.TempDir())
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), gitRepoSizeTimeout)
		defer cancel()

		// The fake stands in for a file call that hangs: it ignores ctx and
		// only returns when released.
		release := make(chan struct{})
		finished := make(chan struct{})
		count := int64(7)
		read := func(context.Context, vfs.Path) (git.RepositorySize, error) {
			defer close(finished)
			<-release
			return git.RepositorySize{TrackedFileCount: &count}, nil
		}

		start := time.Now()
		size, ok := readGitRepoSize(ctx, root, read)
		assert.False(t, ok)
		assert.Equal(t, git.RepositorySize{}, size)
		assert.Equal(t, gitRepoSizeTimeout+gitRepoSizeGrace, time.Since(start))
		select {
		case <-finished:
			t.Fatal("the read finished, so the caller did not return while it was blocked")
		default:
		}

		// A result that arrives later is not used.
		close(release)
		<-finished
	})
}
