package phases

import (
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/dbr"
	"github.com/databricks/cli/libs/env"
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
