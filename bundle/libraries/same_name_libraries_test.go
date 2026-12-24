package libraries

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/dyn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCheckSameNameUploadsTreatsASymlinkAsTheSameFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("creating symlinks needs extra privileges on Windows")
	}
	root := t.TempDir()
	for _, dir := range []string{"a", "b"} {
		require.NoError(t, os.MkdirAll(filepath.Join(root, dir), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(root, dir, "code.tgz"), []byte(dir), 0o644))
	}
	require.NoError(t, os.Symlink("a", filepath.Join(root, "link")))

	lib := func(path string) []LocationToUpdate {
		return []LocationToUpdate{{configPath: dyn.MustPathFromString(path)}}
	}
	b := &bundle.Bundle{SyncRootPath: root}

	diags := checkSameNameUploads(b, map[string][]LocationToUpdate{
		filepath.Join(root, "a", "code.tgz"):    lib("resources.jobs.job.tasks[0].ai_runtime_task.code_source_path"),
		filepath.Join(root, "link", "code.tgz"): lib("resources.jobs.job.tasks[1].ai_runtime_task.code_source_path"),
	})
	assert.Empty(t, diags)

	diags = checkSameNameUploads(b, map[string][]LocationToUpdate{
		filepath.Join(root, "a", "code.tgz"):    lib("resources.jobs.job.tasks[0].ai_runtime_task.code_source_path"),
		filepath.Join(root, "link", "code.tgz"): lib("resources.jobs.job.tasks[1].ai_runtime_task.code_source_path"),
		filepath.Join(root, "b", "code.tgz"):    lib("artifacts.code.files[0].remote_path"),
	})
	require.Len(t, diags, 1)
	assert.Equal(t, "Duplicate local library names: code.tgz", diags[0].Summary)
	assert.Equal(t, "Local library names must be unique but found libraries with the same name: a/code.tgz, b/code.tgz", diags[0].Detail)
	assert.Equal(t, "artifacts.code.files[0].source", diags[0].Paths[1].String())
}
