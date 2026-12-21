package resourcemutator_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/bundle/config/mutator/resourcemutator"

	"github.com/stretchr/testify/assert"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/dyn"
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
		// The empty notebook is kept; the round trip through the dynamic configuration forces it.
		{Notebook: &pipelines.NotebookLibrary{}, ForceSendFields: []string{"Notebook"}},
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

	v := b.Config.Value()
	assert.False(t, v.Get("resources").Get("pipelines").Get("unset").Get("libraries").IsValid())
	assert.Equal(t, dyn.KindSequence, v.Get("resources").Get("pipelines").Get("empty").Get("libraries").Kind())
}
