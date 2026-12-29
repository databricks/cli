package libraries

import (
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

func TestCheckSources(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "code.tgz"), nil, 0o644))
	require.NoError(t, os.Mkdir(filepath.Join(dir, "src"), 0o755))

	b := &bundle.Bundle{SyncRootPath: dir}
	loc := diag.Location{File: "databricks.yml", Line: 3, Column: 5}
	field := structpath.MustParsePath("resources.jobs.job.tasks[0].ai_runtime_task.code_source_path")
	libs := map[string][]LocationToUpdate{
		filepath.Join(dir, "code.tgz"):    nil,
		filepath.Join(dir, "missing.whl"): {{location: loc, configPath: field}, {configPath: field}, {}},
		filepath.Join(dir, "src"):         nil,
	}

	diags := CheckSources(libs).Apply(t.Context(), b)
	require.Len(t, diags, 2)
	assert.Equal(t, "file doesn't exist missing.whl", diags[0].Summary)
	assert.Equal(t, []diag.Location{loc}, diags[0].Locations)
	require.Len(t, diags[0].Paths, 1)
	assert.Equal(t, "resources.jobs.job.tasks[0].ai_runtime_task.code_source_path", diags[0].Paths[0].String())
	assert.Equal(t, "src is a directory, expected a file", diags[1].Summary)
}

func TestCheckSourcesUnreadable(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "code.tgz"), nil, 0o644))
	b := &bundle.Bundle{SyncRootPath: dir}

	// A path through a file: not a missing file on every OS, but never readable.
	libs := map[string][]LocationToUpdate{filepath.Join(dir, "code.tgz", "inner.whl"): nil}
	diags := CheckSources(libs).Apply(t.Context(), b)
	require.Len(t, diags, 1)
	assert.Contains(t, diags[0].Summary, "code.tgz/inner.whl")

	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("file mode 000 doesn't deny reads on Windows or for root")
	}
	locked := filepath.Join(dir, "locked.tgz")
	require.NoError(t, os.WriteFile(locked, nil, 0o000))
	diags = CheckSources(map[string][]LocationToUpdate{locked: nil}).Apply(t.Context(), b)
	require.Len(t, diags, 1)
	assert.Equal(t, "unable to open locked.tgz: permission denied", diags[0].Summary)
}
