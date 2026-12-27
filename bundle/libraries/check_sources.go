package libraries

import (
	"context"
	"errors"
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
// code_source_path or a file removed after "bundle plan". [CheckSameNameUploads] runs
// right after it and compares only files that can be read; the unreadable ones are
// reported here.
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
		ds := checkSource(source, displayLibraryPath(b, source))
		if len(ds) == 0 {
			continue
		}
		d := ds[0]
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

// checkSource reports why the upload could not read source, or nothing if it can.
func checkSource(source, display string) diag.Diagnostics {
	f, err := os.Open(source)
	if errors.Is(err, fs.ErrNotExist) {
		return diag.Errorf("file doesn't exist %s", display)
	}
	if err != nil {
		return diag.Errorf("unable to open %s: %s", display, errors.Unwrap(err))
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return diag.Errorf("unable to read %s: %s", display, err)
	}
	if info.IsDir() {
		return diag.Errorf("%s is a directory, expected a file", display)
	}
	return nil
}
