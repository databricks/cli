package resourcemutator

import (
	"context"
	"maps"
	"slices"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/featureengineering"
	"github.com/databricks/cli/libs/structs/structaccess"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/databricks-sdk-go/service/ml"
)

type validateMaterializationSetNotifications struct{}

func ValidateMaterializationSetNotifications() bundle.Mutator {
	return &validateMaterializationSetNotifications{}
}

func (m *validateMaterializationSetNotifications) Name() string {
	return "ValidateMaterializationSetNotifications"
}

func (m *validateMaterializationSetNotifications) Apply(_ context.Context, b *bundle.Bundle) diag.Diagnostics {
	var diags diag.Diagnostics
	for _, setKey := range slices.Sorted(maps.Keys(b.Config.Resources.MaterializationSets)) {
		set := b.Config.Resources.MaterializationSets[setKey]
		if set == nil {
			continue
		}
		members := slices.Clone(set.MaterializedFeatures)
		if !slices.ContainsFunc(members, func(member ml.MaterializedFeature) bool { return member.Notifications != nil }) {
			continue
		}
		// Resolve names for comparison without changing deployment references.
		for i, member := range members {
			if path, ok := structpath.PureReferenceToPath(member.FeatureName); ok {
				value, err := structaccess.Get(&b.Config, path)
				if err != nil {
					return diags.Extend(diag.FromErr(err))
				}
				name, ok := value.(string)
				if !ok {
					return diags.Extend(diag.Errorf("feature_name reference %q must resolve to a string", member.FeatureName))
				}
				members[i].FeatureName = name
			}
		}
		if i, err := featureengineering.ValidateMaterializationSetNotifications(members); err != nil {
			path := structpath.NewPath(nil, "resources", "materialization_sets", setKey, "materialized_features", i, "notifications")
			invalid := diag.Errorf("Invalid notifications for feature '%s': %s", set.MaterializedFeatures[i].FeatureName, err)
			invalid[0].Paths = []*structpath.PathNode{path}
			invalid[0].Locations = b.Config.GetLocationsOf(path)
			diags = diags.Extend(invalid)
		}
	}
	return diags
}
