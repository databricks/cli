package python

import (
	"cmp"
	"slices"

	"github.com/databricks/cli/bundle/config/mutator/resourcemutator"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/structs/structpath"
)

// duplicateResourceKeyErrors reports resources that Python code defined in the
// load_resources phase under a key the YAML configuration already has. In that
// phase the Python side (_append_resources in databricks/bundles/build.py) copies
// YAML resources unchanged and writes only the ones Python defines, so a resource
// it changes was defined twice. The message is the one validate.UniqueResourceKeys
// gives for a key defined in two YAML files.
func duplicateResourceKeyErrors(leftRoot, rightRoot dyn.Value, keys resourcemutator.ResourceKeySet) diag.Diagnostics {
	resourceKeys := keys.ToArray()
	slices.SortFunc(resourceKeys, func(a, b resourcemutator.ResourceKey) int {
		return cmp.Or(cmp.Compare(a.Type, b.Type), cmp.Compare(a.Name, b.Name))
	})

	var diags diag.Diagnostics
	for _, key := range resourceKeys {
		path := dyn.NewPath(dyn.Key("resources"), dyn.Key(key.Type), dyn.Key(key.Name))
		yamlValue := leftRoot.Get("resources").Get(key.Type).Get(key.Name)
		pythonValue := rightRoot.Get("resources").Get(key.Type).Get(key.Name)
		locations := slices.Concat(yamlValue.Locations(), removeVirtualLocations(pythonValue.Locations()))

		diags = append(diags, diag.Diagnostic{
			Severity:  diag.Error,
			Summary:   "multiple resources or scripts have been defined with the same key: " + key.Name,
			Locations: locations,
			Paths:     []*structpath.PathNode{dyn.ToStructPath(path)},
		})
	}
	return diags
}
