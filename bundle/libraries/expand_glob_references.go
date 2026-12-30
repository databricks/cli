package libraries

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/patchwheel"
)

type expand struct{}

func matchError(p dyn.Path, l []diag.Location, message string) diag.Diagnostic {
	return diag.Diagnostic{
		Severity:  diag.Error,
		Summary:   message,
		Locations: l,
		Paths:     dyn.ToStructPaths(p),
	}
}

func getLibDetails(v dyn.Value) (string, string, bool) {
	m := v.MustMap()
	whl, ok := m.GetByString("whl")
	if ok {
		return whl.MustString(), "whl", true
	}

	jar, ok := m.GetByString("jar")
	if ok {
		return jar.MustString(), "jar", true
	}

	return "", "", false
}

func findMatches(ctx context.Context, b *bundle.Bundle, path string) ([]string, error) {
	matches, err := filepath.Glob(filepath.Join(b.SyncRootPath, path))
	if err != nil {
		return nil, err
	}

	if len(matches) == 0 {
		if isGlobPattern(path) {
			return nil, fmt.Errorf("no files match pattern: %s", path)
		} else {
			return nil, fmt.Errorf("file doesn't exist %s", path)
		}
	}

	matches = patchwheel.FilterLatestWheels(ctx, matches)

	// We make the matched path relative to the sync root path before storing it
	// to allow upload mutator to distinguish between local and remote paths
	for i, match := range matches {
		matches[i], err = filepath.Rel(b.SyncRootPath, match)
		if err != nil {
			return nil, err
		}
	}

	return matches, nil
}

// Checks if the path is a glob pattern
// It can contain *, [] or ? characters
func isGlobPattern(path string) bool {
	return strings.ContainsAny(path, "*?[")
}

func expandLibraries(ctx context.Context, b *bundle.Bundle, p dyn.Path, v dyn.Value) (diag.Diagnostics, []dyn.Value) {
	var output []dyn.Value
	var diags diag.Diagnostics

	libs := v.MustSequence()
	for i, lib := range libs {
		lp := p.Append(dyn.Index(i))
		path, libType, supported := getLibDetails(lib)
		if !supported || !config.IsLibraryLocal(path) {
			output = append(output, lib)
			continue
		}

		lp = lp.Append(dyn.Key(libType))

		matches, err := findMatches(ctx, b, path)
		if err != nil {
			diags = diags.Append(matchError(lp, lib.Locations(), err.Error()))
			continue
		}

		for _, match := range matches {
			output = append(output, dyn.NewValue(map[string]dyn.Value{
				libType: dyn.NewValue(match, lib.Locations()),
			}, lib.Locations()))
		}
	}

	return diags, output
}

func expandEnvironmentDeps(ctx context.Context, b *bundle.Bundle, p dyn.Path, v dyn.Value) (diag.Diagnostics, []dyn.Value) {
	var output []dyn.Value
	var diags diag.Diagnostics

	deps := v.MustSequence()
	for i, dep := range deps {
		lp := p.Append(dyn.Index(i))
		path := dep.MustString()
		if !config.IsEnvironmentDependencyLocal(path) {
			output = append(output, dep)
			continue
		}

		// Strip extras before globbing so "[...]" isn't read as a glob class, then re-append.
		path, extras := patchwheel.SplitWheelExtras(path)

		matches, err := findMatches(ctx, b, path)
		if err != nil {
			diags = diags.Append(matchError(lp, dep.Locations(), err.Error()))
			continue
		}

		for _, match := range matches {
			value := match + extras
			// A match at the sync root has lost its "./". Restore it only where the bare
			// name is a file by the older rules but a requirement under the newer rules
			// (my.pkg); other names (mypkg, a directory) expand as they always did.
			if config.NeedsLocalDependencyPrefix(value) {
				value = "./" + value
			}
			output = append(output, dyn.NewValue(value, dep.Locations()))
		}
	}

	return diags, output
}

type expandPattern struct {
	pattern dyn.Pattern
	fn      func(ctx context.Context, b *bundle.Bundle, p dyn.Path, v dyn.Value) (diag.Diagnostics, []dyn.Value)
}

// FieldPatterns returns the fields that hold library paths, which the build points at
// the uploaded libraries.
func FieldPatterns() []dyn.Pattern {
	return []dyn.Pattern{
		config.TaskLibrariesPattern,
		config.ForEachTaskLibrariesPattern,
		config.AiRuntimeCodeSourcePattern,
		config.ForEachAiRuntimeCodeSourcePattern,
		config.EnvDepsPattern,
		config.PipelineEnvDepsPattern,
		config.PipelineTestingEnvDepsPattern,
		config.ClusterLibrariesPattern,
	}
}

var clusterPolicyLibrariesPattern = dyn.NewPattern(
	dyn.Key("resources"),
	dyn.Key("cluster_policies"),
	dyn.AnyKey(),
	dyn.Key("libraries"),
)

// LibraryListPatterns returns the fields that hold lists of compute.Library entries.
// Cluster policy libraries are not uploaded or expanded, so only validation uses them.
func LibraryListPatterns() []dyn.Pattern {
	return []dyn.Pattern{
		config.TaskLibrariesPattern,
		config.ForEachTaskLibrariesPattern,
		config.ClusterLibrariesPattern,
		clusterPolicyLibrariesPattern,
	}
}

func (e *expand) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	expanders := []expandPattern{
		{
			pattern: config.TaskLibrariesPattern,
			fn:      expandLibraries,
		},
		{
			pattern: config.ForEachTaskLibrariesPattern,
			fn:      expandLibraries,
		},
		{
			pattern: config.EnvDepsPattern,
			fn:      expandEnvironmentDeps,
		},
		{
			pattern: config.PipelineEnvDepsPattern,
			fn:      expandEnvironmentDeps,
		},
		{
			pattern: config.PipelineTestingEnvDepsPattern,
			fn:      expandEnvironmentDeps,
		},
		{
			pattern: config.ClusterLibrariesPattern,
			fn:      expandLibraries,
		},
	}

	var diags diag.Diagnostics

	err := b.Config.Mutate(func(v dyn.Value) (dyn.Value, error) {
		var err error
		for _, expander := range expanders {
			v, err = dyn.MapByPattern(v, expander.pattern, func(p dyn.Path, lv dyn.Value) (dyn.Value, error) {
				// A task libraries or environment dependencies key with no value, as left when
				// every entry is commented out, has nothing to expand.
				if lv.Kind() == dyn.KindNil {
					return lv, nil
				}
				d, output := expander.fn(ctx, b, p, lv)
				diags = diags.Extend(d)
				return dyn.NewValue(output, lv.Locations()), nil
			})
			if err != nil {
				return dyn.InvalidValue, err
			}
		}

		return v, nil
	})
	if err != nil {
		diags = diags.Extend(diag.FromErr(err))
	}

	return diags
}

func (e *expand) Name() string {
	return "libraries.ExpandGlobReferences"
}

// ExpandGlobReferences expands any glob references in the libraries or environments section
// to corresponding local paths.
// We only expand local paths (i.e. paths that are relative to the sync root path).
// After expanding we make the paths relative to the sync root path to allow upload mutator later in the chain to
// distinguish between local and remote paths.
func ExpandGlobReferences() bundle.Mutator {
	return &expand{}
}
