package python

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/databricks/cli/bundle/config/mutator/resourcemutator"
	"github.com/databricks/cli/bundle/config/validate"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/structs/structpath"
)

// duplicateResourceKeyErrors reports resources that Python code defined in the
// load_resources phase under a key the YAML configuration already has. In that
// phase the Python side (_append_resources in databricks/bundles/build.py) copies
// YAML resources and writes only the ones Python defines, so a changed resource
// with a Python location was defined twice. A changed resource without one was
// altered by the round trip through Python, for example a NEL in a string, and
// keeps the generic error.
func duplicateResourceKeyErrors(leftRoot, rightRoot dyn.Value, keys resourcemutator.ResourceKeySet) diag.Diagnostics {
	resourceKeys := keys.ToArray()
	slices.SortFunc(resourceKeys, func(a, b resourcemutator.ResourceKey) int {
		return cmp.Or(cmp.Compare(a.Type, b.Type), cmp.Compare(a.Name, b.Name))
	})

	var diags diag.Diagnostics
	var unexplained []resourcemutator.ResourceKey
	for _, key := range resourceKeys {
		yamlValue := leftRoot.Get("resources").Get(key.Type).Get(key.Name)
		pythonValue := rightRoot.Get("resources").Get(key.Type).Get(key.Name)
		pythonLocations := removeVirtualLocations(pythonValue.Locations())
		if len(pythonLocations) == 0 {
			unexplained = append(unexplained, key)
			continue
		}

		diags = append(diags, diag.Diagnostic{
			Severity:  diag.Error,
			Summary:   validate.DuplicateResourceKeySummary(key.Name),
			Locations: slices.Concat(yamlValue.Locations(), pythonLocations),
			Paths:     structpath.NewPathSlice("resources", key.Type, key.Name),
		})
	}

	if len(unexplained) > 0 {
		diags = append(diags, diag.Diagnostic{
			Severity: diag.Error,
			Summary:  fmt.Sprintf("unexpected updated resources: %s", unexplained),
		})
	}
	return diags
}
