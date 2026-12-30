package libraries

import (
	"context"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/exitcode"
	"github.com/databricks/cli/libs/patchwheel"
)

type expand struct{}

func matchError(p dyn.Path, l []diag.Location, err error) diag.Diagnostic {
	return diag.Diagnostic{
		Severity:  diag.Error,
		Summary:   err.Error(),
		Locations: l,
		Paths:     dyn.ToStructPaths(p),
		// The error from findMatches decides the exit status: a library file that does not exist is a file system error,
		// a malformed pattern a usage error.
		Err: err,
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
		// A malformed pattern is a configuration error.
		return nil, exitcode.AsUsage(err)
	}

	if len(matches) == 0 {
		if isGlobPattern(path) {
			return nil, exitcode.WithCause("no files match pattern: "+path, fs.ErrNotExist)
		} else {
			return nil, exitcode.WithCause("file doesn't exist "+path, fs.ErrNotExist)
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
		if !supported || !IsLibraryLocal(path) {
			output = append(output, lib)
			continue
		}

		lp = lp.Append(dyn.Key(libType))

		matches, err := findMatches(ctx, b, path)
		if err != nil {
			diags = diags.Append(matchError(lp, lib.Locations(), err))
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
		if !IsEnvironmentDependencyLocal(path) {
			output = append(output, dep)
			continue
		}

		// Strip extras before globbing so "[...]" isn't read as a glob class, then re-append.
		path, extras := patchwheel.SplitWheelExtras(path)

		matches, err := findMatches(ctx, b, path)
		if err != nil {
			diags = diags.Append(matchError(lp, dep.Locations(), err))
			continue
		}

		for _, match := range matches {
			value := match + extras
			// A match at the sync root has lost its "./". Restore it only where the bare
			// name is a file by the older rules but a requirement by isRequirement
			// (my.pkg); other names (mypkg, a directory) expand as they always did.
			if isRequirement(value) && !isPackage(value) && !isMavenCoordinate(value) {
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

var taskLibrariesPattern = dyn.NewPattern(
	dyn.Key("resources"),
	dyn.Key("jobs"),
	dyn.AnyKey(),
	dyn.Key("tasks"),
	dyn.AnyIndex(),
	dyn.Key("libraries"),
)

var forEachTaskLibrariesPattern = dyn.NewPattern(
	dyn.Key("resources"),
	dyn.Key("jobs"),
	dyn.AnyKey(),
	dyn.Key("tasks"),
	dyn.AnyIndex(),
	dyn.Key("for_each_task"),
	dyn.Key("task"),
	dyn.Key("libraries"),
)

var aiRuntimeCodeSourcePattern = dyn.NewPattern(
	dyn.Key("resources"),
	dyn.Key("jobs"),
	dyn.AnyKey(),
	dyn.Key("tasks"),
	dyn.AnyIndex(),
	dyn.Key("ai_runtime_task"),
	dyn.Key("code_source_path"),
)

var forEachAiRuntimeCodeSourcePattern = dyn.NewPattern(
	dyn.Key("resources"),
	dyn.Key("jobs"),
	dyn.AnyKey(),
	dyn.Key("tasks"),
	dyn.AnyIndex(),
	dyn.Key("for_each_task"),
	dyn.Key("task"),
	dyn.Key("ai_runtime_task"),
	dyn.Key("code_source_path"),
)

var envDepsPattern = dyn.NewPattern(
	dyn.Key("resources"),
	dyn.Key("jobs"),
	dyn.AnyKey(),
	dyn.Key("environments"),
	dyn.AnyIndex(),
	dyn.Key("spec"),
	dyn.Key("dependencies"),
)

var pipelineEnvDepsPattern = dyn.NewPattern(
	dyn.Key("resources"),
	dyn.Key("pipelines"),
	dyn.AnyKey(),
	dyn.Key("environment"),
	dyn.Key("dependencies"),
)

var pipelineTestingEnvDepsPattern = dyn.NewPattern(
	dyn.Key("resources"),
	dyn.Key("pipelines"),
	dyn.AnyKey(),
	dyn.Key("testing"),
	dyn.Key("environment"),
	dyn.Key("dependencies"),
)

var clusterLibrariesPattern = dyn.NewPattern(
	dyn.Key("resources"),
	dyn.Key("clusters"),
	dyn.AnyKey(),
	dyn.Key("libraries"),
)

// FieldPatterns returns the fields that hold library paths, which the build points at
// the uploaded libraries.
func FieldPatterns() []dyn.Pattern {
	return []dyn.Pattern{
		taskLibrariesPattern,
		forEachTaskLibrariesPattern,
		aiRuntimeCodeSourcePattern,
		forEachAiRuntimeCodeSourcePattern,
		envDepsPattern,
		pipelineEnvDepsPattern,
		pipelineTestingEnvDepsPattern,
		clusterLibrariesPattern,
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
		taskLibrariesPattern,
		forEachTaskLibrariesPattern,
		clusterLibrariesPattern,
		clusterPolicyLibrariesPattern,
	}
}

func (e *expand) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	expanders := []expandPattern{
		{
			pattern: taskLibrariesPattern,
			fn:      expandLibraries,
		},
		{
			pattern: forEachTaskLibrariesPattern,
			fn:      expandLibraries,
		},
		{
			pattern: envDepsPattern,
			fn:      expandEnvironmentDeps,
		},
		{
			pattern: pipelineEnvDepsPattern,
			fn:      expandEnvironmentDeps,
		},
		{
			pattern: pipelineTestingEnvDepsPattern,
			fn:      expandEnvironmentDeps,
		},
		{
			pattern: clusterLibrariesPattern,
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
