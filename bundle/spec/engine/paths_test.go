package engine

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/bundle/spec/rt"
	"github.com/databricks/cli/libs/diag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The rules compare and join paths with "/" (spec L4: file_of(.) == root_file, where root_file is
// bundle_root + "/" + name), so the builtins must give one form on every OS. The state is given the
// Windows separator and Windows paths; the comparisons of the include rules must hold as they do
// with slash paths.
func TestPathBuiltinsUseSlashes(t *testing.T) {
	for _, c := range []struct {
		name string
		sep  rune
		dir  string
		root string
		inc  string
	}{
		{"posix", '/', "/b/x", "/b/x/databricks.yml", "/b/x/resources/extra.yml"},
		{"windows", '\\', `C:\b\x`, `C:\b\x\databricks.yml`, `C:\b\x\resources\extra.yml`},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := &state{dir: c.dir, sep: c.sep, meta: &Meta{Files: []string{"", c.root, c.inc}}}
			rootFile := rt.Concat(rt.Concat(s.bundleRoot(), rt.Some("/")), rt.Some("databricks.yml"))
			inRoot := s.fileOf(FieldMeta{Pos: Pos{File: 1, Line: 1, Col: 1}, Pres: Set})
			inInclude := s.fileOf(FieldMeta{Pos: Pos{File: 2, Line: 1, Col: 1}, Pres: Set})

			// file_of(.) == root_file, the expression of spec lines 85 to 89
			assert.True(t, rt.Truthy(rt.Eq(inRoot, rootFile)), "%s == %s", inRoot.V, rootFile.V)
			assert.False(t, rt.Truthy(rt.Eq(inInclude, rootFile)))
			// a value without a location is taken as written in the root file
			assert.Equal(t, rootFile, s.fileOf(FieldMeta{}))

			// dir(file_of(.)) + "/" + p, the expression of local_abs and of the sync paths
			assert.Equal(t, s.bundleRoot(), rt.Dir(inRoot))
			assert.True(t, rt.Truthy(rt.Under(rt.Dir(inInclude), s.bundleRoot())))
			assert.Equal(t, rt.Some("resources"), rt.Rel(s.bundleRoot(), rt.Dir(inInclude)))
			// the folders of a slash path are slash paths
			assert.Contains(t, rt.Ancestors(inInclude).V, s.bundleRoot().V)
		})
	}
}

// A sync path outside the bundle root moves the sync root to the folder that holds both, and the
// paths, the patterns and the local paths of the resources are relative to it (Go sync_infer_root.go,
// rewrite_sync_paths.go). The rules of the other fields read the sync paths as written, after the
// sync paths themselves were rewritten.
func TestSyncRootAboveTheBundleRoot(t *testing.T) {
	top := t.TempDir()
	for _, dir := range []string{"app", "shared"} {
		require.NoError(t, os.MkdirAll(filepath.Join(top, dir), 0o755))
	}
	require.NoError(t, os.WriteFile(filepath.Join(top, "shared", "main.py"), []byte("print(1)\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(top, "app", "databricks.yml"), []byte(`bundle:
  name: b
workspace:
  host: https://acme.test
sync:
  paths:
    - .
    - ../shared
  exclude:
    - ../shared/*.txt
resources:
  jobs:
    j:
      tasks:
        - task_key: t
          spark_python_task:
            python_file: ../shared/main.py
`), 0o644))
	cfg, _, ds := LoadAt(t.Context(), filepath.Join(top, "app"), StageInit, Inputs{Target: "default", User: testUser})
	for _, d := range ds {
		assert.NotEqual(t, diag.Error, d.Severity, d.Summary)
	}
	assert.Equal(t, []string{"app", "shared"}, cfg.Sync.Paths)
	assert.Equal(t, []string{"shared/*.txt"}, cfg.Sync.Exclude)
	assert.Equal(t, "/Workspace/Users/"+testUser.UserName+"/.bundle/b/default/files/shared/main.py", cfg.Resources.Jobs["j"].Tasks[0].SparkPythonTask.PythonFile)
}
