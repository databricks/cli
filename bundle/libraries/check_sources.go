package libraries

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"slices"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
)

// CheckSources reports the libraries to upload that the upload could not read: missing
// files, directories and files it can't open. Deploy runs it before artifacts.CleanUp,
// which deletes the files the deployed resources still use, so a bad path fails the
// deploy with nothing deleted. Build catches missing wheels and jars, but not a bad
// code_source_path or a file removed after "bundle plan". [CheckSameNameUploads], which
// runs next to it, compares the files that exist and leaves unreadable ones to the
// upload, which only runs after the cleanup.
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
		summary := checkSource(source, displayLibraryPath(b, source))
		if summary == "" {
			continue
		}
		d := diag.Diagnostic{
			Severity: diag.Error,
			Summary:  summary,
		}
		seen := make(map[string]bool)
		for _, l := range c.libs[source] {
			// Glob matches and the default files entry of an artifact have no
			// location in the configuration.
			if l.location.File != "" {
				d.Locations = append(d.Locations, l.location)
			}
			configPath := configPathOfSource(l.configPath)
			if len(configPath) == 0 || seen[configPath.String()] {
				continue
			}
			seen[configPath.String()] = true
			d.Paths = append(d.Paths, dyn.ToStructPath(configPath))
		}
		diags = diags.Append(d)
	}
	return diags
}

// checkSource returns why the upload could not read source, or "" if it can.
func checkSource(source, display string) string {
	f, err := os.Open(source)
	if errors.Is(err, fs.ErrNotExist) {
		return "file doesn't exist " + display
	}
	if err != nil {
		return fmt.Sprintf("unable to open %s: %s", display, errors.Unwrap(err))
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return fmt.Sprintf("unable to read %s: %s", display, err)
	}
	if info.IsDir() {
		return display + " is a directory, expected a file"
	}
	return ""
}
