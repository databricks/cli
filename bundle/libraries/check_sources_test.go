package libraries

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/diag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCheckSources(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "code.tgz"), nil, 0o644))
	require.NoError(t, os.Mkdir(filepath.Join(dir, "src"), 0o755))

	b := &bundle.Bundle{SyncRootPath: dir}
	loc := diag.Location{File: "databricks.yml", Line: 3, Column: 5}
	libs := map[string][]LocationToUpdate{
		filepath.Join(dir, "code.tgz"):    nil,
		filepath.Join(dir, "missing.whl"): {{location: loc}},
		filepath.Join(dir, "src"):         nil,
	}

	diags := CheckSources(libs).Apply(t.Context(), b)
	require.Len(t, diags, 2)
	assert.Equal(t, "file doesn't exist missing.whl", diags[0].Summary)
	assert.Equal(t, []diag.Location{loc}, diags[0].Locations)
	assert.Equal(t, "src is a directory, expected a file", diags[1].Summary)
}
