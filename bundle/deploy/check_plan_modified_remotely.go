package deploy

import (
	"context"
	"maps"
	"slices"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
)

type checkPlanModifiedRemotely struct {
	plan *deployplan.Plan
}

func (*checkPlanModifiedRemotely) Name() string {
	return "CheckPlanModifiedRemotely"
}

// CheckPlanModifiedRemotely checks the plan's remote snapshot against the last
// deployment, including when applying a saved plan that skips PreDeployChecks.
// Lineage and serial validation ensure that a saved plan still uses this baseline.
// API update preconditions separately protect against edits after the snapshot.
func CheckPlanModifiedRemotely(plan *deployplan.Plan) *checkPlanModifiedRemotely {
	return &checkPlanModifiedRemotely{plan: plan}
}

func (m *checkPlanModifiedRemotely) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	state := b.DeploymentBundle.ExportState(ctx)
	var diags diag.Diagnostics
	for _, key := range slices.Sorted(maps.Keys(m.plan.Plan)) {
		entry := m.plan.Plan[key]
		if !dresources.GetResourceConfig(config.GetResourceTypeFromKey(key)).RequireEtag {
			continue
		}
		if entry.IsStateOnly() || (entry.Action != deployplan.Update && entry.Action != deployplan.Recreate) {
			continue
		}
		etag, err := dresources.RemoteEtag(entry.RemoteState)
		path, pathErr := structpath.ParsePath(key)
		if pathErr != nil {
			diags = diags.Extend(diag.FromErr(pathErr))
			continue
		}
		if err != nil {
			diagnostic := diag.Errorf("plan for %s is missing its remote etag", key)
			diagnostic[0].Detail = "Run 'bundle plan' again before deploying."
			diagnostic[0].Paths = []*structpath.PathNode{path}
			diagnostic[0].Locations = b.Config.GetLocationsOf(path)
			// A plan made without the snapshot, not a configuration that does not validate.
			diagnostic[0].Err = err
			diags = diags.Extend(diagnostic)
			continue
		}
		diags = diags.Extend(checkEtagConsent(b, path, state[key].ETag, etag, false))
	}
	return diags
}
