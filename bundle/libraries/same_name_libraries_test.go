package libraries

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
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
		return []LocationToUpdate{{configPath: structpath.MustParsePath(path)}}
	}
	b := &bundle.Bundle{SyncRootPath: root}

	diags := checkSameNameUploads(b, map[string][]LocationToUpdate{
		filepath.Join(root, "a", "code.tgz"):    lib("resources.jobs.job.tasks[0].ai_runtime_task.code_source_path"),
		filepath.Join(root, "link", "code.tgz"): lib("resources.jobs.job.tasks[1].ai_runtime_task.code_source_path"),
	}, nil)
	assert.Empty(t, diags)

	diags = checkSameNameUploads(b, map[string][]LocationToUpdate{
		filepath.Join(root, "a", "code.tgz"):    lib("resources.jobs.job.tasks[0].ai_runtime_task.code_source_path"),
		filepath.Join(root, "link", "code.tgz"): lib("resources.jobs.job.tasks[1].ai_runtime_task.code_source_path"),
		filepath.Join(root, "b", "code.tgz"):    lib("artifacts.code.files[0].remote_path"),
	}, nil)
	require.Len(t, diags, 1)
	assert.Equal(t, "Duplicate local library names: code.tgz", diags[0].Summary)
	assert.Equal(t, "Local library names must be unique but found libraries with the same name: a/code.tgz, b/code.tgz", diags[0].Detail)
	assert.Equal(t, "artifacts.code.files[0].source", diags[0].Paths[1].String())
}

func TestCheckSameNameUploadsComparesTheSourcesOfPatchedWheels(t *testing.T) {
	root := t.TempDir()
	for _, dir := range []string{"a", "b"} {
		require.NoError(t, os.MkdirAll(filepath.Join(root, dir), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(root, dir, "pkg-1.0-py3-none-any.whl"), []byte(dir), 0o644))
	}
	a := filepath.Join(root, "a", "pkg-1.0-py3-none-any.whl")
	b := filepath.Join(root, "b", "pkg-1.0-py3-none-any.whl")
	patchedWheel := func(artifact string) string {
		return filepath.Join(root, ".databricks", "patched_wheels", artifact+"_pkg", "pkg-1.0+1-py3-none-any.whl")
	}
	task := func(i int) LocationToUpdate {
		return LocationToUpdate{
			configPath: structpath.MustParsePath(fmt.Sprintf("resources.jobs.job.tasks[%d].libraries[0].whl", i)),
			location:   diag.Location{File: "databricks.yml", Line: 10 + i, Column: 15},
		}
	}
	bndl := &bundle.Bundle{SyncRootPath: root}

	// One wheel patched for two artifacts: two patched files with one name and the same content.
	diags := checkSameNameUploads(bndl, map[string][]LocationToUpdate{
		patchedWheel("one"): {task(0)},
		patchedWheel("two"): {task(1)},
	}, map[string][]string{
		patchedWheel("one"): {a},
		patchedWheel("two"): {a},
	})
	assert.Empty(t, diags)

	// Two wheels with the same name and modification time, patched to one file.
	diags = checkSameNameUploads(bndl, map[string][]LocationToUpdate{
		patchedWheel("one"): {task(0), task(1)},
	}, map[string][]string{
		patchedWheel("one"): {a, b},
	})
	require.Len(t, diags, 1)
	assert.Equal(t, "Local library names must be unique but found libraries with the same name: a/pkg-1.0-py3-none-any.whl, b/pkg-1.0-py3-none-any.whl", diags[0].Detail)
	assert.Len(t, diags[0].Locations, 2)
}

func TestCheckSameNameUploadsSkipsMissingLocations(t *testing.T) {
	root := t.TempDir()
	bndl := &bundle.Bundle{SyncRootPath: root}
	diags := checkSameNameUploads(bndl, map[string][]LocationToUpdate{
		filepath.Join(root, "a", "code.tgz"): {{
			configPath: structpath.MustParsePath("resources.jobs.job.tasks[0].ai_runtime_task.code_source_path"),
			location:   diag.Location{File: "databricks.yml", Line: 10, Column: 31},
		}},
		// A glob match in an artifact's files has no location.
		filepath.Join(root, "b", "code.tgz"): {{configPath: structpath.MustParsePath("artifacts.code.files[0].remote_path")}},
		// A saved plan has no references for its files.
		filepath.Join(root, "c", "code.tgz"): nil,
	}, nil)
	require.Len(t, diags, 1)
	assert.Equal(t, []diag.Location{{File: "databricks.yml", Line: 10, Column: 31}}, diags[0].Locations)
	assert.Equal(t, "Local library names must be unique but found libraries with the same name: a/code.tgz, b/code.tgz, c/code.tgz", diags[0].Detail)
}
