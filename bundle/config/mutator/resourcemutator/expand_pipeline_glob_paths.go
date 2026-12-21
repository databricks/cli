package resourcemutator

import (
	"context"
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
// libPath is the path of lib in the configuration; it is used for the "**" warning.
func (m *expandPipelineGlobPaths) expandLibrary(ctx context.Context, b *bundle.Bundle, libPath *structpath.PathNode, lib pipelines.PipelineLibrary) ([]pipelines.PipelineLibrary, diag.Diagnostics, error) {
	dir := b.BundleRootPath

	// Probe for the path field in the library.
	var field, path string
	var withPath func(path string) pipelines.PipelineLibrary
	switch {
	case lib.Notebook != nil && lib.Notebook.Path != "":
		field, path = "notebook", lib.Notebook.Path
		withPath = func(path string) pipelines.PipelineLibrary {
			nl, notebook := lib, *lib.Notebook
			notebook.Path = path
			nl.Notebook = &notebook
			return nl
		}
	case lib.File != nil && lib.File.Path != "":
		field, path = "file", lib.File.Path
		withPath = func(path string) pipelines.PipelineLibrary {
			nl, file := lib, *lib.File
			file.Path = path
			nl.File = &file
			return nl
		}
	default:
		// Neither of the library paths were found (or the path is empty). This is likely
		// an invalid node, but it isn't this mutator's job to enforce that. Return the original value.
		return []pipelines.PipelineLibrary{lib}, nil, nil
	}

	// If the path is not a local path, return the original value.
	if !libraries.IsLocalPath(path) {
		return []pipelines.PipelineLibrary{lib}, nil, nil
	}

	var diags diag.Diagnostics
	if strings.Contains(path, "**") {
		diags = doubleStarWarning(b, structpath.NewPath(libPath, field, "path"))
	}

	matches, err := filepath.Glob(filepath.Join(dir, path))
	if err != nil {
		return nil, diags, err
	}

	// If there are no matches, return the original value.
	if len(matches) == 0 {
		return []pipelines.PipelineLibrary{lib}, diags, nil
	}

	matches = patchwheel.FilterLatestWheels(ctx, matches)

	// Emit a new value for each match.
	var expanded []pipelines.PipelineLibrary
	for _, match := range matches {
		m, err := filepath.Rel(dir, match)
		if err != nil {
			return nil, diags, err
		}
		expanded = append(expanded, withPath(filepath.ToSlash(m)))
	}

	return expanded, diags, nil
}

// doubleStarWarning warns about a "**" in a local library path: filepath.Glob reads it as
// "*", so it matches exactly one directory level and files at other depths are silently left out.
func doubleStarWarning(b *bundle.Bundle, p *structpath.PathNode) diag.Diagnostics {
	return diag.Diagnostics{{
		Severity:  diag.Warning,
		Summary:   "** in a library path matches exactly one directory level, like *; files at other depths are not included",
		Detail:    "To include the files under a directory at any depth, use a glob library whose include is the directory followed by /**.",
		Locations: b.Config.GetLocationsOf(p),
		Paths:     []*structpath.PathNode{p},
	}}
}

func (m *expandPipelineGlobPaths) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	var diags diag.Diagnostics

	// Visit each pipeline's "libraries" field and expand any glob patterns.
	// Sorted so that warnings come in a stable order.
	for _, name := range slices.Sorted(maps.Keys(b.Config.Resources.Pipelines)) {
		pipeline := b.Config.Resources.Pipelines[name]
		if len(pipeline.Libraries) == 0 {
			continue
		}

		var expanded []pipelines.PipelineLibrary
		// origin[i] is the index of the library that expanded[i] comes from.
		var origin []int
		libraries := structpath.NewPath(nil, "resources", "pipelines", name, "libraries")
		for i, lib := range pipeline.Libraries {
			libs, libDiags, err := m.expandLibrary(ctx, b, structpath.NewIndex(libraries, i), lib)
			diags = diags.Extend(libDiags)
			if err != nil {
				return diags.Extend(diag.FromErr(err))
			}
			expanded = append(expanded, libs...)
			for range libs {
				origin = append(origin, i)
			}
		}
		pipeline.Libraries = expanded

		// An expanded library has the locations of the library it comes from, e.g. the
		// location of the glob. A library never moves to a lower index, so going from the
		// last one down copies from locations that are not overwritten yet.
		for i, o := range slices.Backward(origin) {
			if o != i {
				b.Config.CopyMetadataAt(structpath.NewIndex(libraries, o), structpath.NewIndex(libraries, i))
			}
		}
	}

	return diags
}

func (*expandPipelineGlobPaths) Name() string {
	return "ExpandPipelineGlobPaths"
}
