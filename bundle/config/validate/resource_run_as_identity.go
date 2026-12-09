package validate

import (
	"context"
	"maps"
	"slices"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
)

// ResourceRunAsIdentity errors when a job, pipeline or alert has a run_as that names no
// identity, such as run_as: {} or a field set to a variable that resolves to "". The APIs
// reject it ("run_as object must have user_name or service_principal_name fields filled"),
// which otherwise only surfaces during deploy, after other resources were already changed.
func ResourceRunAsIdentity() bundle.ReadOnlyMutator {
	return &resourceRunAsIdentity{}
}

type resourceRunAsIdentity struct{ bundle.RO }

func (v *resourceRunAsIdentity) Name() string {
	return "validate:resource_run_as_identity"
}

func (v *resourceRunAsIdentity) Apply(_ context.Context, b *bundle.Bundle) diag.Diagnostics {
	var diags diag.Diagnostics

	// Map iteration order is randomized; sort by key for stable output.
	for _, key := range slices.Sorted(maps.Keys(b.Config.Resources.Jobs)) {
		runAs := b.Config.Resources.Jobs[key].RunAs
		if runAs != nil && runAs.UserName == "" && runAs.ServicePrincipalName == "" && runAs.GroupName == "" {
			diags = append(diags, emptyRunAsError(b, "jobs", key))
		}
	}
	for _, key := range slices.Sorted(maps.Keys(b.Config.Resources.Pipelines)) {
		runAs := b.Config.Resources.Pipelines[key].RunAs
		if runAs != nil && runAs.UserName == "" && runAs.ServicePrincipalName == "" && runAs.GroupName == "" {
			diags = append(diags, emptyRunAsError(b, "pipelines", key))
		}
	}
	for _, key := range slices.Sorted(maps.Keys(b.Config.Resources.Alerts)) {
		runAs := b.Config.Resources.Alerts[key].RunAs
		if runAs != nil && runAs.UserName == "" && runAs.ServicePrincipalName == "" {
			diags = append(diags, emptyRunAsError(b, "alerts", key))
		}
	}

	return diags
}

func emptyRunAsError(b *bundle.Bundle, resourceType, key string) diag.Diagnostic {
	path := structpath.NewPath(nil, "resources", resourceType, key, "run_as")
	return diag.Diagnostic{
		Severity:  diag.Error,
		Summary:   "run_as names no identity",
		Detail:    "Set user_name, service_principal_name or group_name, or remove run_as to use the bundle's run_as.",
		Locations: b.Config.GetLocationsOf(path),
		Paths:     []*structpath.PathNode{path},
	}
}
