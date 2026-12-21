package resourcemutator

import (
	"context"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/libraries"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/patchwheel"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/databricks-sdk-go/service/pipelines"
)

type expandPipelineGlobPaths struct{}

func ExpandPipelineGlobPaths() bundle.Mutator {
	return &expandPipelineGlobPaths{}
}

// expandLibrary returns the libraries that replace lib: one per match of its glob path.
func (m *expandPipelineGlobPaths) expandLibrary(ctx context.Context, dir string, lib pipelines.PipelineLibrary) ([]pipelines.PipelineLibrary, error) {
	// Probe for the path field in the library.
	var path string
	var withPath func(path string) pipelines.PipelineLibrary
	switch {
	case lib.Notebook != nil && lib.Notebook.Path != "":
		path = lib.Notebook.Path
		withPath = func(path string) pipelines.PipelineLibrary {
			nl, notebook := lib, *lib.Notebook
			notebook.Path = path
			nl.Notebook = &notebook
			return nl
		}
	case lib.File != nil && lib.File.Path != "":
		path = lib.File.Path
		withPath = func(path string) pipelines.PipelineLibrary {
			nl, file := lib, *lib.File
			file.Path = path
			nl.File = &file
			return nl
		}
	default:
		// Neither of the library paths were found (or the path is empty). This is likely
		// an invalid node, but it isn't this mutator's job to enforce that. Return the original value.
		return []pipelines.PipelineLibrary{lib}, nil
	}

	// If the path is not a local path, return the original value.
	if !libraries.IsLocalPath(path) {
		return []pipelines.PipelineLibrary{lib}, nil
	}

	matches, err := filepath.Glob(filepath.Join(dir, path))
	if err != nil {
		return nil, err
	}

	// If there are no matches, return the original value.
	if len(matches) == 0 {
		return []pipelines.PipelineLibrary{lib}, nil
	}

	matches = patchwheel.FilterLatestWheels(ctx, matches)

	// Emit a new value for each match.
	var expanded []pipelines.PipelineLibrary
	for _, match := range matches {
		m, err := filepath.Rel(dir, match)
		if err != nil {
			return nil, err
		}
		expanded = append(expanded, withPath(filepath.ToSlash(m)))
	}

	return expanded, nil
}

// doubleStarWarning warns about a "**" in a local library path: filepath.Glob reads it as
// "*", so it matches one directory level and deeper files are silently left out.
func doubleStarWarning(b *bundle.Bundle, key string, i int, lib pipelines.PipelineLibrary) diag.Diagnostics {
	var field, path string
	switch {
	case lib.Notebook != nil && lib.Notebook.Path != "":
		field, path = "notebook", lib.Notebook.Path
	case lib.File != nil && lib.File.Path != "":
		field, path = "file", lib.File.Path
	}
	if !strings.Contains(path, "**") || !libraries.IsLocalPath(path) {
		return nil
	}
	p := structpath.NewPath(nil, "resources", "pipelines", key, "libraries", i, field, "path")
	return diag.Diagnostics{{
		Severity:  diag.Warning,
		Summary:   fmt.Sprintf("** in %q matches a single directory level, like *; files in deeper directories are not included", path),
		Detail:    "To include the files under a directory at any depth, use a glob library whose include is the directory followed by /**.",
		Locations: b.Config.GetLocationsOf(p),
		Paths:     []*structpath.PathNode{p},
	}}
}

func (m *expandPipelineGlobPaths) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	var diags diag.Diagnostics

	// Visit each pipeline's "libraries" field and expand any glob patterns.
	// Sorted so that warnings come in a stable order.
	for _, key := range slices.Sorted(maps.Keys(b.Config.Resources.Pipelines)) {
		pipeline := b.Config.Resources.Pipelines[key]
		if len(pipeline.Libraries) == 0 {
			continue
		}

		var expanded []pipelines.PipelineLibrary
		for i, lib := range pipeline.Libraries {
			diags = diags.Extend(doubleStarWarning(b, key, i, lib))
			libs, err := m.expandLibrary(ctx, b.BundleRootPath, lib)
			if err != nil {
				return diags.Extend(diag.FromErr(err))
			}
			expanded = append(expanded, libs...)
		}
		pipeline.Libraries = expanded
	}

	return diags
}

func (*expandPipelineGlobPaths) Name() string {
	return "ExpandPipelineGlobPaths"
}
