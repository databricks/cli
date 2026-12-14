package loader

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/diag"
)

type processRootIncludes struct{}

// ProcessRootIncludes expands the patterns in the configuration's include list
// into a list of mutators for each matching file.
func ProcessRootIncludes() bundle.Mutator {
	return &processRootIncludes{}
}

func (m *processRootIncludes) Name() string {
	return "ProcessRootIncludes"
}

// hasGlobCharacters checks if a path contains any glob characters.
func hasGlobCharacters(path string) (string, bool) {
	// List of glob characters supported by the filepath package in [filepath.Match]
	globCharacters := []string{"*", "?", "[", "]", "^"}
	for _, char := range globCharacters {
		if strings.Contains(path, char) {
			return char, true
		}
	}
	return "", false
}

func (m *processRootIncludes) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	var out []bundle.Mutator

	// Preserve the raw include patterns before they are replaced below with the
	// expanded list of loaded files, so IsFileIncluded can re-match against them.
	patterns := b.Config.Include
	b.SetIncludePatterns(patterns)

	// Conventional roots are not include fragments. Ordinary databricks.json
	// fragments remain includable when they have no top-level bundle key.
	rootNames := append(slices.Clone(config.YAMLFileNames), filepath.Base(b.ConfigFilePath))
	if isRoot, _ := config.IsBundleRootFile(filepath.Join(b.BundleRootPath, "databricks.json")); isRoot {
		rootNames = append(rootNames, "databricks.json")
	}
	// Map with files we've already seen to avoid loading them twice.
	seen := make(map[string]bool)
	for _, name := range rootNames {
		seen[name] = true
	}

	// Maintain list of files in order of files being loaded.
	// This is stored in the bundle configuration for observability.
	var files []string
	var diags diag.Diagnostics

	// We error on glob characters in the bundle root path since they are
	// parsed by [filepath.Glob] as being glob patterns and thus can cause
	// unexpected behavior.
	//
	// The standard library does not support globbing relative paths from a specified
	// base directory. To support this, we can either:
	// 1. Change CWD to the bundle root path before calling [filepath.Glob]
	// 2. Implement our own custom globbing function. We can use [filepath.Match] to do so.
	if char, ok := hasGlobCharacters(b.BundleRootPath); ok {
		diags = diags.Append(diag.Diagnostic{
			Severity: diag.Error,
			Summary:  "Bundle root path contains glob pattern characters",
			Detail:   fmt.Sprintf("The path to the bundle root %s contains glob pattern character %q. Please remove the character from this path to use bundle commands.", b.BundleRootPath, char),
		})

		return diags
	}

	// For each glob, find all files to load.
	// Ordering of the list of globs is maintained in the output.
	// For matches that appear in multiple globs, only the first is kept.
	for entryIndex, entry := range b.Config.Include {
		// Include paths must be relative.
		if filepath.IsAbs(entry) {
			return diag.Errorf("%s: includes must be relative paths", entry)
		}

		// Anchor includes to the bundle root path.
		matches, err := filepath.Glob(filepath.Join(b.BundleRootPath, entry))
		if err != nil {
			return diag.FromErr(err)
		}

		// If the entry is not a glob pattern and no matches found,
		// return an error because the file defined is not found
		if len(matches) == 0 && !strings.ContainsAny(entry, "*?[") {
			return diag.Errorf("%s defined in 'include' section does not match any files", entry)
		}

		// Filter matches to ones we haven't seen yet.
		var includes []string
	matchLoop:
		for _, match := range matches {
			rel, err := filepath.Rel(b.BundleRootPath, match)
			if err != nil {
				return diag.FromErr(err)
			}
			if _, ok := seen[rel]; ok {
				continue
			}
			for _, name := range rootNames {
				if !strings.EqualFold(rel, name) {
					continue
				}
				selected, err := os.Stat(filepath.Join(b.BundleRootPath, name))
				if errors.Is(err, os.ErrNotExist) {
					continue
				}
				if err != nil {
					return diag.FromErr(err)
				}
				matched, err := os.Stat(match)
				if err != nil {
					return diag.FromErr(err)
				}
				if os.SameFile(selected, matched) {
					continue matchLoop
				}
			}
			seen[rel] = true
			if !config.IsConfigFile(rel) {
				diags = diags.Append(diag.Diagnostic{
					Severity: diag.Error,
					Summary:  "Files in the 'include' configuration section must be YAML or JSON files.",
					Detail:   fmt.Sprintf("The file %s in the 'include' configuration section is not a YAML or JSON file, and only such files are supported. To include files to sync, specify them in the 'sync.include' configuration section instead.", rel),
					// The match's index within the glob is unrelated to the entry's position in the include list.
					Locations: b.Config.GetLocations(fmt.Sprintf("include[%d]", entryIndex)),
				})
				continue
			}
			includes = append(includes, rel)
		}

		if len(diags) > 0 {
			return diags
		}

		// Add matches to list of mutators to return.
		slices.Sort(includes)
		files = append(files, includes...)
		for _, include := range includes {
			out = append(out, ProcessInclude(filepath.Join(b.BundleRootPath, include), include))
		}
	}

	// Track number of bundle YAML (or JSON) files in the configuration. The +1 is there
	// to account for the root configuration file.
	b.Metrics.ConfigurationFileCount = int64(len(files)) + 1

	// ProcessInclude merges into the configuration via [config.Root.Merge], so it does
	// not need its own mutator scope. Giving each included file one would re-convert the
	// whole accumulated configuration per file, making load quadratic in the number of
	// included files (~20 minutes for 6000 files).
	bundle.ApplySeqInScopeContext(ctx, b, out...)

	// Swap out the original include patterns with the expanded globs. This is done after
	// the includes are merged: [config.Root.Merge] reloads the typed configuration from
	// the dynamic tree, which still holds the patterns, followed by the include sections
	// of included files (merging concatenates sequences). Those are kept as they are.
	// Include is omitempty, so an empty list is absent from the configuration.
	b.Config.Include = append(files, b.Config.Include[len(patterns):]...)
	return nil
}
