package engine

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/spec/rt"
	"github.com/databricks/cli/libs/diag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The rules compare and join paths with "/" (spec L4: file_of(value) == root_file, where root_file is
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
			inRoot := s.fileOf(placed(nil, Pos{File: 1, Line: 1, Col: 1}, Set))
			inInclude := s.fileOf(placed(nil, Pos{File: 2, Line: 1, Col: 1}, Set))

			// file_of(value) == root_file, the expression of spec lines 85 to 89
			assert.True(t, rt.Truthy(rt.Eq(inRoot, rootFile)), "%s == %s", inRoot.V, rootFile.V)
			assert.False(t, rt.Truthy(rt.Eq(inInclude, rootFile)))
			// a value without a location is taken as written in the root file
			assert.Equal(t, rootFile, s.fileOf(FieldMeta{}))

			// dir(file_of(value)) + "/" + p, the expression of local_abs and of the sync paths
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

// A sync pattern that resolves outside the sync root is kept as the rewrite gives it, without a
// diagnostic of Initialize (rewrite_sync_paths.go:34-44, 59-69).
func TestSyncPatternOutsideTheRootGivesNoWarning(t *testing.T) {
	cfg, _, ds := loadText(t, "bundle:\n  name: b\nworkspace:\n  host: https://acme.test\nsync:\n  include:\n    - ../sibling/*.txt\n  exclude:\n    - ../sibling/skip.txt\n")
	assert.Empty(t, ds)
	assert.Equal(t, []string{"../sibling/*.txt"}, cfg.Sync.Include)
	assert.Equal(t, []string{"../sibling/skip.txt"}, cfg.Sync.Exclude)
}

// A sync pattern of an included file is joined to the folder of that file, whatever its form, without
// a diagnostic (rewrite_sync_paths.go:34-44).
func TestSyncPatternOfAnIncludedFileGivesNoWarning(t *testing.T) {
	dir := writeBundle(t, map[string]string{
		"databricks.yml":     "bundle:\n  name: b\nworkspace:\n  host: https://acme.test\ninclude:\n  - resources/sync.yml\n",
		"resources/sync.yml": "sync:\n  include:\n    - \"*.py\"\n    - sub/\n    - \"!skip.py\"\n",
	})
	cfg, _, ds := LoadAt(t.Context(), dir, StageInit, Inputs{Target: "default", User: testUser})
	assert.Empty(t, ds)
	assert.Equal(t, []string{"resources/*.py", "resources/sub", "resources/!skip.py"}, cfg.Sync.Include)
}

// A root written as exactly /Workspace has none of the prefixes Go skips ("/Workspace/",
// "/Volumes/"), so it gets the prefix again, without a diagnostic (prepend_workspace_prefix.go:42-54).
func TestExactWorkspaceRootGivesNoWarning(t *testing.T) {
	cfg, _, ds := loadText(t, "bundle:\n  name: b\nworkspace:\n  host: https://acme.test\n  root_path: /Workspace\n")
	assert.Empty(t, ds)
	assert.Equal(t, "/Workspace/Workspace", cfg.Workspace.RootPath)
}

// In development Go accepts a root that holds the user name anywhere in its text, as a part of a
// longer name too (validate_target_mode.go:103-113), without a diagnostic.
func TestDevRootWithUserNameAsSubstringGivesNoWarning(t *testing.T) {
	_, _, ds := loadText(t, "bundle:\n  name: b\n  mode: development\nworkspace:\n  host: https://acme.test\n  root_path: /Workspace/Users/someone/steve-tests\n")
	assert.Empty(t, ds)
}

// The steps that join and compare paths compute on slash paths and use the separators of the
// machine only where they read the disk and in the two fields the engine writes as paths of the
// machine. The state is given the Windows separator and Windows paths, as in
// TestPathBuiltinsUseSlashes; the same sources on a POSIX machine are the control.
func TestArtifactPathsWithBackslashes(t *testing.T) {
	for _, c := range []struct {
		name    string
		sep     rune
		file    string
		sources []string
		want    []string
		path    string
		wheels  string
		native  string
	}{
		{
			"windows", '\\', `C:\b\x\databricks.yml`,
			[]string{`dist\*.whl`, `..\out\a.whl`, `C:\abs\a.whl`, `\\host\share\a.whl`, "sub/b.whl", `\rooted\c.whl`},
			[]string{"C:/b/x/dist/*.whl", "C:/b/out/a.whl", "C:/abs/a.whl", "//host/share/a.whl", "C:/b/x/sub/b.whl", "C:/b/x/rooted/c.whl"},
			`C:\b\x\pkg`, "C:/b/x/pkg/dist/*.whl", `C:\b\x\pkg\dist\*.whl`,
		},
		{
			"posix", '/', "/b/x/databricks.yml",
			[]string{"dist/*.whl", "../out/a.whl", "/abs/a.whl", "sub/b.whl"},
			[]string{"/b/x/dist/*.whl", "/b/out/a.whl", "/abs/a.whl", "/b/x/sub/b.whl"},
			"/b/x/pkg", "/b/x/pkg/dist/*.whl", "/b/x/pkg/dist/*.whl",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := &state{sep: c.sep, meta: &Meta{Files: []string{"", c.file}}}
			a := &config.Artifact{}
			for _, src := range c.sources {
				a.Files = append(a.Files, config.ArtifactFile{Source: src})
			}
			s.artifactSources(a, &ArtifactMeta{Self: placed(nil, Pos{File: 1, Line: 1, Col: 1}, Set)})
			var got []string
			for _, f := range a.Files {
				got = append(got, f.Source)
			}
			assert.Equal(t, c.want, got)

			// the files default of a wheel artifact, and the form the engine writes at the end
			assert.Equal(t, c.wheels, wheelFiles(s.slash(c.path)))
			assert.Equal(t, c.native, s.native(c.wheels))
		})
	}
}

func TestOsAbs(t *testing.T) {
	win, posix := &state{sep: '\\'}, &state{sep: '/'}
	for p, want := range map[string]bool{"C:/x": true, "c:/": true, "//host/share": true, "/x": false, "x/y": false, "C:x": false, "///x": false} {
		assert.Equal(t, want, win.osAbs(p), p)
	}
	for p, want := range map[string]bool{"/x": true, "x": false, "C:/x": false} {
		assert.Equal(t, want, posix.osAbs(p), p)
	}
}

// The pattern of a pipeline library is relative to the folder of the file that wrote it, and a
// match is written relative to that folder with slashes.
func TestPipelineLibraryPatternWithBackslashes(t *testing.T) {
	s := &state{sep: '\\', meta: &Meta{Files: []string{"", `C:\b\x\databricks.yml`, `C:\b\x\resources\p.yml`}}}
	dir, pattern := s.libraryPattern(placed(nil, Pos{File: 2, Line: 3, Col: 1}, Set), `nb\*.py`)
	assert.Equal(t, "C:/b/x/resources", dir)
	assert.Equal(t, "C:/b/x/resources/nb/*.py", pattern)
	assert.Equal(t, `C:\b\x\resources\nb\*.py`, s.native(pattern))
	rel, ok := s.relTo(dir, `C:\b\x\resources\nb\a.py`)
	assert.True(t, ok)
	assert.Equal(t, "nb/a.py", rel)
	_, pattern = s.libraryPattern(placed(nil, Pos{File: 2, Line: 3, Col: 1}, Set), "../src/*.sql")
	assert.Equal(t, "C:/b/x/src/*.sql", pattern)
}

// field in a message is the path of the field as Go writes it: names with dots, an element as its
// index, and a key that is not a field name in brackets.
func TestFieldPath(t *testing.T) {
	assert.Equal(t, "resources.pipelines.p.libraries[0].file.path", fieldPath("resources", "pipelines", "p", "libraries", 0, "file", "path"))
	assert.Equal(t, "resources.jobs['a.b'].name", fieldPath("resources", "jobs", "a.b", "name"))
}
