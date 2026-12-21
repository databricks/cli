package validate

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/dynvar"
)

type referenceableResourceKeys struct{ bundle.RO }

// ReferenceableResourceKeys rejects a resource whose key cannot appear in a ${...}
// reference when the CLI links something to it with such a reference: the direct
// engine links permissions and grants to their resource, and CaptureUCDependencies
// links resources to the bundle catalog or schema they are in and genie agents to the
// bundle volumes they list. Planning or deploying what is linked would fail.
//
// Keys made of letters, digits, hyphens and underscores can be referenced, including
// all-digit keys such as 123. Keys that start with a hyphen or end with a hyphen or
// an underscore, such as -job or 0job_, cannot.
func ReferenceableResourceKeys() bundle.ReadOnlyMutator {
	return &referenceableResourceKeys{}
}

func (*referenceableResourceKeys) Name() string {
	return "validate:referenceable_resource_keys"
}

var resourcePattern = dyn.NewPattern(dyn.Key("resources"), dyn.AnyKey(), dyn.AnyKey())

func (*referenceableResourceKeys) Apply(_ context.Context, b *bundle.Bundle) diag.Diagnostics {
	var diags diag.Diagnostics

	root := b.Config.Value()
	_, err := dyn.MapByPattern(root, resourcePattern, func(p dyn.Path, v dyn.Value) (dyn.Value, error) {
		if dynvar.IsPureVariableReference("${" + p.String() + "}") {
			return v, nil
		}
		group, key := p[1].Key(), p[2].Key()
		for _, linked := range linkedByReference(root, group, key, v) {
			diags = diags.Append(diag.Diagnostic{
				Severity: diag.Error,
				Summary:  fmt.Sprintf("resource key %q cannot be referenced, so %s cannot be deployed", key, linked),
				Detail: "Permissions and grants are linked to their resource, resources to the bundle catalog " +
					"or schema they are in, and genie agents to the bundle volumes they list, with a " +
					"${resources...} reference. " +
					"Rename the key to use only letters, digits, hyphens and underscores, starting with a letter, " +
					"digit or underscore and ending with a letter or a digit. If the resource is already deployed, " +
					"keep it: before the rename, in every target it is deployed to (-t TARGET), run " +
					"\"databricks bundle deployment migrate\" if the target still uses Terraform state, note the " +
					"resource ID from \"databricks bundle summary -o json\" and run " +
					"\"databricks bundle deployment unbind KEY\" (\"unbind -- KEY\" for a key that starts with a " +
					"hyphen). After the rename, run \"databricks bundle deployment bind NEW_KEY RESOURCE_ID\" in " +
					"each of those targets. Otherwise the next deploy deletes the resource and creates a new one.",
				Locations: v.Locations(),
				Paths:     dyn.ToStructPaths(p),
			})
		}
		return v, nil
	})
	if err != nil {
		return diags.Extend(diag.FromErr(err))
	}

	// Resources are visited in random order.
	slices.SortStableFunc(diags, func(a, b diag.Diagnostic) int {
		return cmp.Compare(a.Paths[0].String(), b.Paths[0].String())
	})
	return diags
}

// linkedByReference returns what the CLI links to resources.<group>.<key> with a
// reference to it.
func linkedByReference(root dyn.Value, group, key string, v dyn.Value) []string {
	var linked []string
	// The direct engine plans a permissions list even when it is empty. Only on a
	// cluster policy does an empty list get this far: ApplyBundlePermissions drops it
	// and FixPermissions fills it for every other group, but both skip cluster policies.
	// SecretScopeFixups, which runs after this check, drops an empty list on a secret
	// scope, so only a scope with permissions gets an ACL node.
	_, hasPermissions := v.Get("permissions").AsSequence()
	if group == "secret_scopes" {
		hasPermissions = hasItems(v, "permissions")
	}
	if hasPermissions {
		linked = append(linked, "its permissions")
	}
	if hasItems(v, "grants") {
		linked = append(linked, "its grants")
	}
	if group == "catalogs" || group == "schemas" || group == "volumes" {
		// CaptureUCDependencies writes this reference into the resources in the catalog or
		// schema, and into the genie agent volume paths that list the volume.
		linked = append(linked, resourcesContaining(root, fmt.Sprintf("${resources.%s.%s.name}", group, key))...)
	}
	return linked
}

// hasItems reports whether field is a non-empty list. The direct engine skips a new
// grants node with an empty list (ResourceGrants.IsEmptyState), so it needs no reference.
func hasItems(v dyn.Value, field string) bool {
	items, ok := v.Get(field).AsSequence()
	return ok && len(items) > 0
}

// resourcesContaining returns the sorted paths of the resources with a string value
// that contains s.
func resourcesContaining(root dyn.Value, s string) []string {
	var paths []string
	_, _ = dyn.MapByPattern(root, resourcePattern, func(p dyn.Path, v dyn.Value) (dyn.Value, error) {
		found := false
		_ = dyn.WalkReadOnly(v, func(_ dyn.Path, v dyn.Value) error {
			str, ok := v.AsString()
			found = found || (ok && strings.Contains(str, s))
			return nil
		})
		if found {
			paths = append(paths, p.String())
		}
		return v, nil
	})
	slices.Sort(paths)
	return paths
}
