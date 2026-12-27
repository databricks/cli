package rules

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
)

// renameResourceKeyDetail tells the user how to rename a resource key that is not allowed.
const renameResourceKeyDetail = "Rename the key. Renaming a deployed resource deletes it and creates it again under the new key; to keep it, run `bundle deployment unbind` first, then bind it again under the new key."

// The direct engine cannot resolve a resource key with "." or "[". The commands that only read a
// deployment (destroy, summary, unbind) warn instead, so that such a deployment can be removed.
// Runs after the Python mutators so resources defined in Python are checked too.
//
//spec:check resources
//spec:locations exact
//spec:arg allowStar b.AllowStarInResourceKey
func noPathSyntaxInResourceKey(value config.Resources, allowStar bool) diag.Diagnostics {
	return resourceKeyDiagnostics(value, allowStar, ".[", `resource key %q must not contain "." or "["`)
}

// resourceKeyDiagnostics reports each resource key that holds one of chars, in the order of the
// keys' paths (a key is unique across the resource types).
func resourceKeyDiagnostics(resources config.Resources, allowStar bool, chars, summary string) diag.Diagnostics {
	severity := diag.Error
	if allowStar {
		severity = diag.Warning
	}
	var diags diag.Diagnostics
	for _, group := range resources.AllResources() {
		for key := range group.Resources {
			if !strings.ContainsAny(key, chars) {
				continue
			}
			diags = append(diags, diag.Diagnostic{
				Severity: severity,
				Summary:  fmt.Sprintf(summary, key),
				Detail:   renameResourceKeyDetail,
				Paths:    []*structpath.PathNode{structpath.NewPath(nil, "resources", group.Description.PluralName, key)},
			})
		}
	}
	slices.SortFunc(diags, func(a, b diag.Diagnostic) int {
		return cmp.Compare(a.Paths[0].String(), b.Paths[0].String())
	})
	return diags
}
