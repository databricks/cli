package mutator

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/databricks/cli/libs/dyn/merge"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/variable"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/convert"
	"github.com/databricks/cli/libs/dyn/dynvar"
	"github.com/databricks/cli/libs/structs/structpath"
)

/*
For pathological cases, output and time grow exponentially.

On my laptop, timings for acceptance/bundle/variables/complex-cycle:
rounds           time

	 9          0.10s
	10          0.13s
	11          0.27s
	12          0.68s
	13          1.98s
	14          6.28s
	15         21.70s
	16         78.16s
*/
const maxResolutionRounds = 11

// List of prefixes to be used by default in ResolveVariableReferencesOnlyResources/ResolveVariableReferencesWithoutResources
// Prefixes specify which references are resolves, e.g. ${bundle...} and so on.
// This list does not include "artifacts" because this section will be modified in build phase and variable resolution happens in initialize phase.
// This list does not include "resources" because some of those references are known after resource is deployed.
var defaultPrefixes = []string{
	"bundle",
	"workspace",
	"variables",
}

var artifactPath = dyn.MustPathFromString("artifacts")

// LoadGitDetails sets bundle.git.bundle_root_path to the bundle's folder in its Git repository, as
// found on disk. A folder can be named like a reference, such as bundles/${bundle.target}, so the
// value is a path to keep as it is, not a string to resolve.
var gitBundleRootPath = dyn.MustPathFromString("bundle.git.bundle_root_path")

type resolveVariableReferences struct {
	prefixes    []string
	pattern     dyn.Pattern
	lookupFn    func(dyn.Value, dyn.Path, *bundle.Bundle) (dyn.Value, error)
	allowPathFn func(dyn.Path) bool
	extraRounds int

	// includeResources allows resolving variables in 'resources', otherwise, they are excluded.
	//
	// includeResources can be used with appropriate pattern to avoid resolving variables
	// outside of 'resources'.
	includeResources bool

	artifactsReferenceUsed   bool
	embeddedReferenceToNull  bool
	validateVolumeSchemaRefs bool

	// excludePaths lists variable reference paths (e.g. "workspace.file_path") whose
	// resolution should be skipped. References to these paths remain unresolved so a
	// later mutator can set the value and re-run resolution.
	excludePaths []string
}

func ResolveVariableReferencesOnlyResources(prefixes ...string) bundle.Mutator {
	if len(prefixes) == 0 {
		prefixes = defaultPrefixes
	}
	return &resolveVariableReferences{
		prefixes:         prefixes,
		lookupFn:         lookup,
		extraRounds:      maxResolutionRounds - 1,
		pattern:          dyn.NewPattern(dyn.Key("resources")),
		includeResources: true,
	}
}

func ResolveVariableReferencesWithoutResources(prefixes ...string) bundle.Mutator {
	if len(prefixes) == 0 {
		prefixes = defaultPrefixes
	}
	return &resolveVariableReferences{
		prefixes:    prefixes,
		lookupFn:    lookup,
		extraRounds: maxResolutionRounds - 1,
	}
}

func ResolveVariableReferencesInLookup() bundle.Mutator {
	return &resolveVariableReferences{
		prefixes:    defaultPrefixes,
		pattern:     dyn.NewPattern(dyn.Key("variables"), dyn.AnyKey(), dyn.Key("lookup")),
		lookupFn:    lookupForVariables,
		extraRounds: maxResolutionRounds - 1,
	}
}

// ResolveVariableReferencesInGit resolves references in bundle.git only, for a command that reads
// the Git settings without running Initialize. It leaves ${workspace.*} references unresolved,
// since only Initialize sets those values.
func ResolveVariableReferencesInGit() bundle.Mutator {
	return &resolveVariableReferences{
		prefixes:    []string{"bundle", "variables"},
		pattern:     dyn.NewPattern(dyn.Key("bundle"), dyn.Key("git")),
		lookupFn:    lookup,
		extraRounds: maxResolutionRounds - 1,
	}
}

// ResolveVolumePathReferencesOnlyResources resolves only references to resources.volumes.*.volume_path.
func ResolveVolumePathReferencesOnlyResources() bundle.Mutator {
	return &resolveVariableReferences{
		prefixes:                 []string{"resources"},
		lookupFn:                 lookup,
		allowPathFn:              isVolumePathReferencePath,
		extraRounds:              maxResolutionRounds - 1,
		includeResources:         true,
		validateVolumeSchemaRefs: true,
	}
}

func lookup(v dyn.Value, path dyn.Path, b *bundle.Bundle) (dyn.Value, error) {
	if b.IsSourceLinkedDeployment() {
		if path.String() == "workspace.file_path" {
			return dyn.V(b.RemoteFilePath()), nil
		}
	}
	// Future opportunity: if we lookup this path in both the given root
	// and the synthesized root, we know if it was explicitly set or implied to be empty.
	// Then we can emit a warning if it was not explicitly set.
	return dyn.GetByPath(v, path)
}

func lookupForVariables(v dyn.Value, path dyn.Path, b *bundle.Bundle) (dyn.Value, error) {
	if path[0].Key() != "variables" {
		return lookup(v, path, b)
	}

	varV, err := dyn.GetByPath(v, path[:len(path)-1])
	if err != nil {
		return dyn.InvalidValue, err
	}

	var vv variable.Variable
	err = convert.ToTyped(&vv, varV)
	if err != nil {
		return dyn.InvalidValue, err
	}

	if vv.Lookup != nil && vv.Lookup.String() != "" {
		return dyn.InvalidValue, errors.New("lookup variables cannot contain references to another lookup variables")
	}

	return lookup(v, path, b)
}

func (m *resolveVariableReferences) Name() string {
	if m.includeResources {
		return "ResolveVariableReferences(resources)"
	} else {
		return "ResolveVariableReferences"
	}
}

func (m *resolveVariableReferences) Validate(ctx context.Context, b *bundle.Bundle) error {
	return nil
}

func (m *resolveVariableReferences) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	prefixes := make([]dyn.Path, len(m.prefixes))
	for i, prefix := range m.prefixes {
		prefixes[i] = dyn.MustPathFromString(prefix)
	}

	// The path ${var.foo} is a shorthand for ${variables.foo.value}.
	// We rewrite it here to make the resolution logic simpler.
	varPath := dyn.NewPath(dyn.Key("var"))

	var diags diag.Diagnostics
	if m.validateVolumeSchemaRefs {
		diags = diags.Extend(validateVolumeSchemaReferences(b))
		if diags.HasError() {
			return diags
		}
	}
	maxRounds := 1 + m.extraRounds

	for round := range maxRounds {
		hasUpdates, newDiags := m.resolveOnce(b, prefixes, varPath)

		diags = diags.Extend(newDiags)

		if diags.HasError() {
			break
		}

		if !hasUpdates {
			break
		}

		if round >= maxRounds-1 {
			diags = diags.Append(diag.Diagnostic{
				Severity: diag.Warning,
				Summary:  fmt.Sprintf("Variables references are too deep, stopping resolution after %d rounds. Unresolved variables may remain.", round+1),
				// Would be nice to include names of the variables there, but that would complicate things more
			})
			break
		}
	}

	if m.artifactsReferenceUsed {
		b.Telemetry.ArtifactsReferenceUsed = true
	}
	if m.embeddedReferenceToNull {
		b.Telemetry.EmbeddedReferenceToNull = true
	}

	return diags
}

func validateVolumeSchemaReferences(b *bundle.Bundle) diag.Diagnostics {
	var diags diag.Diagnostics
	for _, volumeName := range slices.Sorted(maps.Keys(b.Config.Resources.Volumes)) {
		volume := b.Config.Resources.Volumes[volumeName]
		if volume == nil {
			continue
		}
		for _, field := range []struct{ name, value string }{
			{"schema_name", volume.SchemaName},
			{"catalog_name", volume.CatalogName},
		} {
			fieldPath := structpath.NewPath(nil, "resources", "volumes", volumeName, field.name)
			_, _ = dynvar.Resolve(dyn.V(field.value), func(path dyn.Path) (dyn.Value, error) {
				if len(path) > 0 && path[0].Key() == "schemas" {
					diags = diags.Append(diag.Diagnostic{
						Severity:  diag.Error,
						Summary:   fmt.Sprintf("volume %q field %q: reference does not exist: ${%s}", volumeName, field.name, path.String()),
						Detail:    fmt.Sprintf("did you mean:\n  ${resources.%s}", path.String()),
						Locations: b.Config.GetLocationsOf(fieldPath),
						Paths:     []*structpath.PathNode{fieldPath},
					})
				}
				return dyn.InvalidValue, dynvar.ErrSkipResolution
			})
		}
	}
	return diags
}

func (m *resolveVariableReferences) resolveOnce(b *bundle.Bundle, prefixes []dyn.Path, varPath dyn.Path) (bool, diag.Diagnostics) {
	var diags diag.Diagnostics
	hasUpdates := false
	err := m.selectivelyMutate(b, func(root dyn.Value) (dyn.Value, error) {
		// Synthesize a copy of the root that has all fields that are present in the type
		// but not set in the dynamic value set to their corresponding empty value.
		// This enables users to interpolate variable references to fields that haven't
		// been explicitly set in the dynamic value.
		//
		// For example: ${bundle.git.origin_url} should resolve to an empty string
		// if a bundle isn't located in a Git repository (yet).
		//
		// This is consistent with the behavior prior to using the dynamic value system.
		//
		// We can ignore the diagnostics return value because we know that the dynamic value
		// has already been normalized when it was first loaded from the configuration file.
		//
		normalized, _ := convert.Normalize(b.Config, root, convert.IncludeMissingFields)
		unresolved := root

		// Resolve around the computed bundle_root_path and put it back afterwards. normalized keeps
		// it for lookups, so ${bundle.git.bundle_root_path} still finds the path, though a reference
		// inside the substituted text is then resolved like any other.
		bundleRootPath, err := dyn.GetByPath(root, gitBundleRootPath)
		if err == nil {
			root, err = dyn.SetByPath(root, gitBundleRootPath, dyn.NilValue)
			if err != nil {
				return dyn.InvalidValue, err
			}
		}

		// If the pattern is nil, we resolve references in the entire configuration.
		root, err = dyn.MapByPattern(root, m.pattern, func(p dyn.Path, v dyn.Value) (dyn.Value, error) {
			// Resolve variable references in all values.
			return dynvar.ResolveWithNilHook(v, func(path dyn.Path) (dyn.Value, error) {
				// Rewrite the shorthand path ${var.foo} into ${variables.foo.value}.
				if path.HasPrefix(varPath) {
					newPath := dyn.NewPath(
						dyn.Key("variables"),
						path[1],
						dyn.Key("value"),
					)

					if len(path) > 2 {
						newPath = newPath.Append(path[2:]...)
					}

					path = newPath
				}

				// If the path starts with "artifacts", we need to add a metric to track if this reference is used.
				if path.HasPrefix(artifactPath) {
					m.artifactsReferenceUsed = true
				}

				// Perform resolution only if the path starts with one of the specified prefixes.
				if slices.ContainsFunc(prefixes, path.HasPrefix) {
					if slices.Contains(m.excludePaths, path.String()) {
						return dyn.InvalidValue, dynvar.ErrSkipResolution
					}
					if m.allowPathFn != nil && !m.allowPathFn(path) {
						return dyn.InvalidValue, dynvar.ErrSkipResolution
					}
					value, err := m.lookupFn(normalized, path, b)
					hasUpdates = hasUpdates || (err == nil && value.IsValid())
					return value, err
				}

				return dyn.InvalidValue, dynvar.ErrSkipResolution
			}, func() { m.embeddedReferenceToNull = true })
		})
		if err != nil {
			return dyn.InvalidValue, err
		}

		if bundleRootPath.IsValid() {
			root, err = dyn.SetByPath(root, gitBundleRootPath, bundleRootPath)
			if err != nil {
				return dyn.InvalidValue, err
			}
		}

		// Normalize the result because variable resolution may have been applied to non-string fields.
		// For example, a variable reference may have been resolved to a integer.
		root, normalizeDiags := convert.Normalize(b.Config, root)
		diags = diags.Extend(normalizeDiags)
		// A string such as "inf" resolved into a numeric field normalizes to +Inf. Keep this round's
		// input so that no +Inf reaches the config, which -o json could not print; the caller stops
		// resolving on the error.
		if floatDiags := config.NonFiniteFloatErrors(root); floatDiags.HasError() {
			diags = diags.Extend(floatDiags)
			return unresolved, nil
		}
		return root, nil
	})
	if err != nil {
		diags = diags.Extend(resolveErrorDiags(err))
	}

	return hasUpdates, diags
}

// resolveErrorDiags renders "did you mean" suggestions as a diagnostic Detail so
// libs/diag owns the multi-line formatting.
func resolveErrorDiags(err error) diag.Diagnostics {
	refErr, ok := errors.AsType[*dynvar.ReferenceError](err)
	if !ok || len(refErr.Suggestions) == 0 {
		return diag.FromErr(err)
	}

	header := "did you mean:"
	if len(refErr.Suggestions) > 1 {
		header = "did you mean one of:"
	}
	var detail strings.Builder
	detail.WriteString(header)
	for _, ref := range refErr.Suggestions {
		detail.WriteString("\n  ${" + ref + "}")
	}

	return diag.Diagnostics{{
		Severity: diag.Error,
		Summary:  refErr.Error(),
		Detail:   detail.String(),
	}}
}

// selectivelyMutate applies a function to a subset of the configuration
func (m *resolveVariableReferences) selectivelyMutate(b *bundle.Bundle, fn func(value dyn.Value) (dyn.Value, error)) error {
	return b.Config.Mutate(func(root dyn.Value) (dyn.Value, error) {
		allKeys, err := getAllKeys(root)
		if err != nil {
			return dyn.InvalidValue, err
		}

		var included []string
		for _, key := range allKeys {
			if key == "resources" {
				if m.includeResources {
					included = append(included, key)
				}
			} else {
				included = append(included, key)
			}
		}

		includedRoot, err := merge.Select(root, included)
		if err != nil {
			return dyn.InvalidValue, err
		}

		excludedRoot, err := merge.AntiSelect(root, included)
		if err != nil {
			return dyn.InvalidValue, err
		}

		updatedRoot, err := fn(includedRoot)
		if err != nil {
			return dyn.InvalidValue, err
		}

		// merge is recursive, but it doesn't matter because keys are mutually exclusive
		return merge.Merge(updatedRoot, excludedRoot)
	})
}

func getAllKeys(root dyn.Value) ([]string, error) {
	var keys []string

	if mapping, ok := root.AsMap(); ok {
		for _, key := range mapping.Keys() {
			if keyString, ok := key.AsString(); ok {
				keys = append(keys, keyString)
			} else {
				return nil, fmt.Errorf("key is not a string: %v", key)
			}
		}
	}

	return keys, nil
}

func isVolumePathReferencePath(path dyn.Path) bool {
	if len(path) != 4 {
		return false
	}
	return path[0].Key() == "resources" &&
		path[1].Key() == "volumes" &&
		path[3].Key() == "volume_path"
}
