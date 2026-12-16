package files_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/deploy/files"
	"github.com/databricks/cli/bundle/libraries"
	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/vfs"
	"github.com/databricks/databricks-sdk-go"
	sdkconfig "github.com/databricks/databricks-sdk-go/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func contentHashBundle(t *testing.T) *bundle.Bundle {
	dir := t.TempDir()
	testutil.WriteFile(t, filepath.Join(dir, "databricks.yml"), "bundle:\n  name: test\n")
	testutil.WriteFile(t, filepath.Join(dir, "src", "a.py"), "print(1)")
	b := &bundle.Bundle{
		BundleRootPath: dir,
		BundleRoot:     vfs.MustNew(dir),
		SyncRootPath:   dir,
		SyncRoot:       vfs.MustNew(dir),
		WorktreeRoot:   vfs.MustNew(dir),
		Config: config.Root{
			Bundle:    config.Bundle{Target: "default"},
			Workspace: config.Workspace{FilePath: "/Workspace/Users/u/.bundle/test/default/files"},
		},
	}
	b.Config.Sync.Paths = []string{"."}
	b.SetWorkpaceClient(&databricks.WorkspaceClient{Config: &sdkconfig.Config{Host: "https://example.test"}})
	return b
}

func hash(t *testing.T, b *bundle.Bundle, libs map[string][]libraries.LocationToUpdate, ignore string) string {
	h, err := files.ContentHash(t.Context(), b, libs, ignore)
	require.NoError(t, err)
	require.Len(t, h, 64)
	return h
}

func TestContentHashCoversSyncedFilesAndArtifacts(t *testing.T) {
	b := contentHashBundle(t)
	wheel := filepath.Join(t.TempDir(), "pkg-0.1-py3-none-any.whl")
	testutil.WriteFile(t, wheel, "wheel v1")
	libs := map[string][]libraries.LocationToUpdate{wheel: nil}

	base := hash(t, b, libs, "")
	assert.Equal(t, base, hash(t, b, libs, ""))

	// Only the artifact changes, as for a rebuilt wheel with new bytes.
	testutil.WriteFile(t, wheel, "wheel v2")
	withNewWheel := hash(t, b, libs, "")
	assert.NotEqual(t, base, withNewWheel)

	// Only a synced file changes.
	testutil.WriteFile(t, filepath.Join(b.SyncRootPath, "src", "a.py"), "print(2)")
	assert.NotEqual(t, withNewWheel, hash(t, b, libs, ""))
}

// A newer modification time with the same bytes, as after a rebuild that wrote the same wheel,
// keeps the hash.
func TestContentHashIgnoresModificationTimes(t *testing.T) {
	b := contentHashBundle(t)
	wheel := filepath.Join(t.TempDir(), "pkg.whl")
	testutil.WriteFile(t, wheel, "wheel")
	libs := map[string][]libraries.LocationToUpdate{wheel: nil}
	base := hash(t, b, libs, "")

	later := time.Now().Add(time.Hour)
	require.NoError(t, os.Chtimes(wheel, later, later))
	require.NoError(t, os.Chtimes(filepath.Join(b.SyncRootPath, "src", "a.py"), later, later))
	assert.Equal(t, base, hash(t, b, libs, ""))
}

func TestContentHashLeavesOutIgnoredFile(t *testing.T) {
	b := contentHashBundle(t)
	base := hash(t, b, nil, "")

	testutil.WriteFile(t, filepath.Join(b.SyncRootPath, "plan.json"), "{}")
	assert.NotEqual(t, base, hash(t, b, nil, ""))
	assert.Equal(t, base, hash(t, b, nil, "plan.json"))
}
