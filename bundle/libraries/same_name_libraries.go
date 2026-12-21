package libraries

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
)

type checkForSameNameLibraries struct{}

type libData struct {
	fullPath   string
	locations  []diag.Location
	paths      []*structpath.PathNode
	otherPaths []string
}

func (c checkForSameNameLibraries) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	var diags diag.Diagnostics
	libs := make(map[string]*libData)

	for _, field := range localLibraryFields(&b.Config.Resources) {
		libPath := *field.value
		lib := filepath.Base(libPath)
		// If the same basename was seen already but full path is different
		// then it's a duplicate. Add the location to the location list.
		lp, ok := libs[lib]
		if !ok {
			libs[lib] = &libData{
				fullPath:   libPath,
				locations:  []diag.Location{b.Config.GetLocationOf(field.path)},
				paths:      []*structpath.PathNode{field.path},
				otherPaths: []string{},
			}
		} else if lp.fullPath != libPath {
			lp.locations = append(lp.locations, b.Config.GetLocationOf(field.path))
			lp.paths = append(lp.paths, field.path)
			lp.otherPaths = append(lp.otherPaths, libPath)
		}
	}

	// Iterate over all the libraries and check if there are any duplicates.
	// Duplicates will have more than one location.
	// If there are duplicates, add a diagnostic.
	for lib, lv := range libs {
		if len(lv.locations) > 1 {
			diags = append(diags, diag.Diagnostic{
				Severity:  diag.Error,
				Summary:   "Duplicate local library names: " + lib,
				Detail:    "Local library names must be unique but found libraries with the same name: " + lv.fullPath + ", " + strings.Join(lv.otherPaths, ", "),
				Locations: lv.locations,
				Paths:     lv.paths,
			})
		}
	}

	return diags
}

func (c checkForSameNameLibraries) Name() string {
	return "CheckForSameNameLibraries"
}

func CheckForSameNameLibraries() bundle.Mutator {
	return checkForSameNameLibraries{}
}
