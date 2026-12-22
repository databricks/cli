package resourcemutator_test

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/bundle/config/mutator/resourcemutator"

	"github.com/stretchr/testify/assert"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/databricks-sdk-go/service/pipelines"
	"github.com/stretchr/testify/require"
)

func touchEmptyFile(t *testing.T, path string) {
	err := os.MkdirAll(filepath.Dir(path), 0o700)
	require.NoError(t, err)
	f, err := os.Create(path)
	require.NoError(t, err)
	f.Close()
}

func collectNotebooks(libraries []pipelines.PipelineLibrary) []string {
	var paths []string
	for _, l := range libraries {
		if l.Notebook != nil {
			paths = append(paths, l.Notebook.Path)
		}
	}

	return paths
}

func collectJars(libraries []pipelines.PipelineLibrary) []string {
	var paths []string
	for _, l := range libraries {
		if l.Jar != "" {
			paths = append(paths, l.Jar)
		}
	}

	return paths
}

func collectMaven(libraries []pipelines.PipelineLibrary) []string {
	var coordinates []string
	for _, l := range libraries {
		if l.Maven != nil {
			coordinates = append(coordinates, l.Maven.Coordinates)
		}
	}

	return coordinates
}

func collectFiles(libraries []pipelines.PipelineLibrary) []string {
	var paths []string
	for _, l := range libraries {
		if l.File != nil {
			paths = append(paths, l.File.Path)
		}
	}

	return paths
}

func TestExpandGlobPathsInPipelinesKeepsOrder(t *testing.T) {
	dir := t.TempDir()
	touchEmptyFile(t, filepath.Join(dir, "a/1.py"))
	touchEmptyFile(t, filepath.Join(dir, "a/2.py"))
	touchEmptyFile(t, filepath.Join(dir, "n.ipynb"))

	glob := &pipelines.FileLibrary{Path: "a/*.py"}
	b := &bundle.Bundle{
		BundleRootPath: dir,
		Config: config.Root{
			Resources: config.Resources{
				Pipelines: map[string]*resources.Pipeline{
					"pipeline": {
						CreatePipeline: pipelines.CreatePipeline{
							Libraries: []pipelines.PipelineLibrary{
								{Notebook: &pipelines.NotebookLibrary{Path: "n.ipynb"}},
								{File: glob},
								{File: &pipelines.FileLibrary{Path: "/Workspace/x.py"}},
								{Notebook: &pipelines.NotebookLibrary{}},
							},
						},
					},
				},
			},
		},
	}

	diags := bundle.Apply(t.Context(), b, resourcemutator.ExpandPipelineGlobPaths())
	require.NoError(t, diags.Error())

	assert.Equal(t, []pipelines.PipelineLibrary{
		{Notebook: &pipelines.NotebookLibrary{Path: "n.ipynb"}},
		{File: &pipelines.FileLibrary{Path: "a/1.py"}},
		{File: &pipelines.FileLibrary{Path: "a/2.py"}},
		{File: &pipelines.FileLibrary{Path: "/Workspace/x.py"}},
		// The empty notebook is kept.
		{Notebook: &pipelines.NotebookLibrary{}},
	}, b.Config.Resources.Pipelines["pipeline"].Libraries)

	// The original library is not modified.
	assert.Equal(t, "a/*.py", glob.Path)
}

func TestExpandGlobPathsInPipelinesWithoutLibraries(t *testing.T) {
	b := &bundle.Bundle{
		BundleRootPath: t.TempDir(),
		Config: config.Root{
			Resources: config.Resources{
				Pipelines: map[string]*resources.Pipeline{
					"unset": {},
					"empty": {
						CreatePipeline: pipelines.CreatePipeline{
							Libraries: []pipelines.PipelineLibrary{},
						},
					},
				},
			},
		},
	}

	diags := bundle.Apply(t.Context(), b, resourcemutator.ExpandPipelineGlobPaths())
	require.NoError(t, diags.Error())

	assert.Nil(t, b.Config.Resources.Pipelines["unset"].Libraries)
	assert.Equal(t, []pipelines.PipelineLibrary{}, b.Config.Resources.Pipelines["empty"].Libraries)
}

func TestExpandGlobPathsInPipelinesKeepsLocations(t *testing.T) {
	dir := t.TempDir()
	touchEmptyFile(t, filepath.Join(dir, "plain.py"))
	touchEmptyFile(t, filepath.Join(dir, "nbs/a.py"))
	touchEmptyFile(t, filepath.Join(dir, "nbs/b.py"))
	touchEmptyFile(t, filepath.Join(dir, "nbs/c.py"))

	root, diags := config.LoadFromBytes("databricks.yml", []byte(`bundle:
  name: test-bundle
resources:
  pipelines:
    p:
      name: p
      libraries:
        - file:
            path: ./plain.py
        - notebook:
            path: ./nbs/*.py
        - file:
            path: ./plain.py
`))
	require.Empty(t, diags)
	b := &bundle.Bundle{BundleRootPath: dir, Config: *root}

	diags = bundle.Apply(t.Context(), b, resourcemutator.ExpandPipelineGlobPaths())
	require.NoError(t, diags.Error())

	// Each expanded library has the location of the glob it comes from, and the
	// library after the glob keeps its own.
	var got []string
	for i, lib := range b.Config.Resources.Pipelines["p"].Libraries {
		field := "file"
		if lib.Notebook != nil {
			field = "notebook"
		}
		got = append(got, b.Config.GetLocation(fmt.Sprintf("resources.pipelines.p.libraries[%d].%s.path", i, field)).String())
	}
	assert.Equal(t, []string{
		"databricks.yml:9:19",
		"databricks.yml:11:19",
		"databricks.yml:11:19",
		"databricks.yml:11:19",
		"databricks.yml:13:19",
	}, got)
}
