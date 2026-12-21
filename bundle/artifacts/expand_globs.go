package artifacts

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/patchwheel"
	"github.com/databricks/cli/libs/structs/structpath"
)

func createGlobError(source string, loc diag.Location, p *structpath.PathNode, message string) diag.Diagnostic {
	// The pattern is an absolute path.
	// Make it relative to the value's location to make it more readable.
	if loc.File != "" {
		rel, err := filepath.Rel(filepath.Dir(loc.File), source)
		if err == nil {
			source = rel
		}
	}

	return diag.Diagnostic{
		Severity:  diag.Error,
		Summary:   fmt.Sprintf("%s: %s", source, message),
		Locations: []diag.Location{loc},
		Paths:     []*structpath.PathNode{p},
	}
}

type expandGlobs struct {
	name string
}

func (e expandGlobs) Name() string {
	return "expandGlobs"
}

func (e expandGlobs) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	artifact := b.Config.Artifacts[e.name]
	if artifact == nil {
		return nil
	}

	// Base path for this mutator.
	// This path is set with the list of expanded globs when done.
	base := structpath.NewPath(nil, "artifacts", e.name, "files")

	var diags diag.Diagnostics
	// Not nil: an artifact left without files has an empty list, which the JSON output
	// shows, not an absent one.
	output := make([]config.ArtifactFile, 0, len(artifact.Files))
	// The file that each entry of output is, or -1 for an entry made from a match.
	var from []int
	// Where the source of an entry made from a match was written: at its pattern.
	matchLocations := map[int][]diag.Location{}
	for i, file := range artifact.Files {
		// A file without a source is not expanded and not kept.
		if file.Source == "" {
			continue
		}

		source := file.Source
		p := structpath.NewPath(base, i, "source")
		loc := b.Config.GetLocationOf(p)

		// Expand any glob reference in files source path
		matches, err := filepath.Glob(source)
		if err != nil {
			diags = diags.Append(createGlobError(source, loc, p, err.Error()))

			// Drop this value from the list; this does not matter since we've raised an error anyway
			continue
		}

		// Note, we're applying this for all artifact types, not just "whl".
		// Rationale:
		//  1. type is optional
		//  2. if you have wheels in other artifact type, maybe you still want the filter logic? impossible to say.
		matches = patchwheel.FilterLatestWheels(ctx, matches)

		if len(matches) == 0 && b.SkipLocalFileValidation {
			d := createGlobError(source, loc, p, "no matching files")
			d.Severity = diag.Warning
			diags = diags.Append(d)
			matches = []string{source}
		}

		if len(matches) == 1 && matches[0] == source {
			// No glob expansion was performed.
			// Keep the file unchanged. We need to ensure that "patched" field remains and not wiped out by code below.
			output = append(output, file)
			from = append(from, i)
			continue
		}

		if len(matches) == 0 {
			diags = diags.Append(createGlobError(source, loc, p, "no matching files"))

			// Drop this value from the list; this does not matter since we've raised an error anyway
			continue
		}

		for _, match := range matches {
			matchLocations[len(output)] = b.Config.GetLocationsOf(p)
			output = append(output, config.ArtifactFile{Source: match})
			from = append(from, -1)
		}
	}

	if diags.HasError() {
		return diags
	}

	// Set the expanded globs back into the configuration.
	artifact.Files = output
	if err := b.Config.MoveListElements(base, from); err != nil {
		return diags.Extend(diag.FromErr(err))
	}
	for i, locations := range matchLocations {
		if err := b.Config.SetLocations(structpath.NewPath(base, i, "source"), locations); err != nil {
			return diags.Extend(diag.FromErr(err))
		}
	}

	return diags
}
