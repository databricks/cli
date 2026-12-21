package validate

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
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

func (*referenceableResourceKeys) Apply(_ context.Context, b *bundle.Bundle) diag.Diagnostics {
	var diags diag.Diagnostics

	for _, resource := range resourcePaths(b) {
		if structpath.IsPureReference("${resources." + resource.group + "." + resource.key + "}") {
			continue
		}
		for _, linked := range linkedByReference(b, resource) {
			diags = diags.Append(diag.Diagnostic{
				Severity: diag.Error,
				Summary:  fmt.Sprintf("resource key %q cannot be referenced, so %s cannot be deployed", resource.key, linked),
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
				Locations: b.Config.GetLocationsOf(resource.path),
				Paths:     []*structpath.PathNode{resource.path},
			})
		}
	}

	// Resources are visited in random order.
	slices.SortStableFunc(diags, func(a, b diag.Diagnostic) int {
		return cmp.Compare(a.Paths[0].String(), b.Paths[0].String())
	})
	return diags
}

type resourcePath struct {
	group, key string
	path       *structpath.PathNode
}

// resourcePaths returns the resources of the configuration, in no particular order.
func resourcePaths(b *bundle.Bundle) []resourcePath {
	var out []resourcePath
	for _, group := range b.Config.Resources.AllResources() {
		name := group.Description.PluralName
		for key := range group.Resources {
			out = append(out, resourcePath{name, key, structpath.NewPath(nil, "resources", name, key)})
		}
	}
	return out
}

// linkedByReference returns what the CLI links to a resource with a reference to it.
func linkedByReference(b *bundle.Bundle, resource resourcePath) []string {
	var linked []string
	// The direct engine plans a permissions list even when it is empty. Only on a
	// cluster policy does an empty list get this far: ApplyBundlePermissions drops it
	// and FixPermissions fills it for every other group, but both skip cluster policies.
	// SecretScopeFixups, which runs after this check, drops an empty list on a secret
	// scope, so only a scope with permissions gets an ACL node.
	permissions, hasPermissions := b.Config.ListLength(structpath.NewDotString(resource.path, "permissions"))
	if resource.group == "secret_scopes" {
		hasPermissions = permissions > 0
	}
	if hasPermissions {
		linked = append(linked, "its permissions")
	}
	// The direct engine skips a new grants node with an empty list
	// (ResourceGrants.IsEmptyState), so it needs no reference.
	if grants, _ := b.Config.ListLength(structpath.NewDotString(resource.path, "grants")); grants > 0 {
		linked = append(linked, "its grants")
	}
	if resource.group == "catalogs" || resource.group == "schemas" || resource.group == "volumes" {
		// CaptureUCDependencies writes this reference into the resources in the catalog or
		// schema, and into the genie agent volume paths that list the volume.
		linked = append(linked, resourcesContaining(b, fmt.Sprintf("${resources.%s.%s.name}", resource.group, resource.key))...)
	}
	return linked
}

// resourcesContaining returns the sorted paths of the resources with a string value
// that contains s.
func resourcesContaining(b *bundle.Bundle, s string) []string {
	var paths []string
	for _, resource := range resourcePaths(b) {
		found := false
		b.Config.WalkStrings(resource.path, func(_ *structpath.PathNode, str string) {
			found = found || strings.Contains(str, s)
		})
		if found {
			paths = append(paths, "resources."+resource.group+"."+resource.key)
		}
	}
	slices.Sort(paths)
	return paths
}
