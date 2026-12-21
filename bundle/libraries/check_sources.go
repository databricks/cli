package libraries

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/diag"
)

// CheckSources reports the libraries to upload that are missing locally or are directories.
// Deploy runs it before artifacts.CleanUp, which deletes the files the deployed resources
// still use, so a bad path fails the deploy with nothing deleted. Build catches missing wheels and jars,
// but not a bad code_source_path or a file removed after "bundle plan". [CheckSameNameUploads],
// which runs next to it, compares the files that exist and leaves missing ones to the upload,
// which only runs after the cleanup.
func CheckSources(libs map[string][]LocationToUpdate) bundle.Mutator {
	return &checkSources{libs: libs}
}

type checkSources struct {
	libs map[string][]LocationToUpdate
}

func (c *checkSources) Name() string {
	return "libraries.CheckSources"
}

func (c *checkSources) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	var diags diag.Diagnostics
	for _, source := range slices.Sorted(maps.Keys(c.libs)) {
		relPath, err := filepath.Rel(b.SyncRootPath, source)
		if err != nil {
			relPath = source
		}
		relPath = filepath.ToSlash(relPath)

		var summary string
		info, err := os.Stat(source)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			summary = "file doesn't exist " + relPath
		case err == nil && info.IsDir():
			summary = relPath + " is a directory, expected a file"
		default:
			// Other errors, such as a permission error, are left to the upload to report.
			continue
		}
		d := diag.Diagnostic{
			Severity: diag.Error,
			Summary:  summary,
		}
		for _, loc := range c.libs[source] {
			d.Locations = append(d.Locations, loc.location)
		}
		diags = diags.Append(d)
	}
	return diags
}
