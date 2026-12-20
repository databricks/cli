package engine

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/libraries"
	"github.com/databricks/databricks-sdk-go/service/pipelines"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIsLocalPathMatchesGo(t *testing.T) {
	for _, p := range []string{
		"a.py", "./a/b.py", "../a.py", "/Workspace/a", "dbfs:/a", "s3://b/a", "file://a", "file:/a", `"a.py"`, "C:\\a", "a:b", "",
	} {
		assert.Equal(t, libraries.IsLocalPath(p), isLocalPath(p), p)
	}
}

func TestStepPipelineLibraries(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"a.py", "b.py", "c.sql", "lib-0.2-py3-none-any.whl", "lib-0.10-py3-none-any.whl"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), nil, 0o644))
	}
	at := func(line int32) FieldMeta { return FieldMeta{Pres: Set, Pos: Pos{File: 1, Line: line}} }
	nb := func(p string, line int32) (pipelines.PipelineLibrary, PipelineLibraryMeta) {
		m := PipelineLibraryMeta{Self: at(line), NotebookMeta: &NotebookLibraryMeta{}}
		m.NotebookMeta.F[fNotebookLibrary_Path] = at(line)
		return pipelines.PipelineLibrary{Notebook: &pipelines.NotebookLibrary{Path: p}}, m
	}
	p, m := &resources.Pipeline{}, &PipelineMeta{}
	for i, path := range []string{"missing*.py", "./*.py", "/Workspace/x", "c.sql", "lib-*.whl"} {
		lib, lm := nb(path, int32(i+1))
		p.Libraries, m.LibrariesMeta = append(p.Libraries, lib), append(m.LibrariesMeta, lm)
	}
	s := &state{
		ctx:  t.Context(),
		cfg:  &config.Root{},
		meta: &Meta{Files: []string{"", filepath.Join(dir, "databricks.yml")}},
		root: &RootMeta{ResourcesMeta: &ResourcesMeta{PipelinesMeta: map[string]*PipelineMeta{"p": m}}},
	}
	s.cfg.Resources.Pipelines = map[string]*resources.Pipeline{"p": p}
	s.stepPipelineLibraries()

	var paths []string
	var lines []int32
	for i := range p.Libraries {
		paths = append(paths, p.Libraries[i].Notebook.Path)
		lines = append(lines, m.LibrariesMeta[i].Self.Pos.Line)
	}
	// no match and a remote path stay; a pattern gives one library per file; a file that matches itself
	// stays; of two versions of a wheel the later one is kept
	assert.Equal(t, []string{"missing*.py", "a.py", "b.py", "/Workspace/x", "c.sql", "lib-0.10-py3-none-any.whl"}, paths)
	assert.Equal(t, []int32{1, 2, 2, 3, 4, 5}, lines, "a copy keeps the location of its library")
}
