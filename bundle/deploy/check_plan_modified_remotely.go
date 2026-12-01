package deploy

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structaccess"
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
		// Only these resources require consent to overwrite an external edit.
		// Genie Spaces deliberately do not enforce etags: backend migrations can
		// change them without a user edit.
		switch config.GetResourceTypeFromKey(key) {
		case "dashboards", "genie_agents":
		default:
			continue
		}
		if entry.IsStateOnly() || (entry.Action != deployplan.Update && entry.Action != deployplan.Recreate) {
			continue
		}
		// A recreate of a missing resource has nothing to overwrite.
		if entry.RemoteState == nil && entry.Action == deployplan.Recreate {
			continue
		}
		// structaccess supports both typed in-memory state and a saved plan's
		// decoded map, without refreshing the plan's observed etag at apply time.
		value, err := structaccess.GetByString(entry.RemoteState, "etag")
		etag, _ := value.(string)
		path, pathErr := structpath.ParsePath(key)
		if pathErr != nil {
			diags = diags.Extend(diag.FromErr(pathErr))
			continue
		}
		var summary, detail string
		if err != nil || etag == "" {
			summary = fmt.Sprintf("plan for %s is missing its remote etag", key)
			detail = "Run 'bundle plan' again before deploying."
		} else if baseline := state[key].ETag; !b.Config.Bundle.Force && baseline != "" && baseline != etag {
			summary = key + " has been modified remotely since the last bundle deployment"
			detail = "Review the remote changes before deploying. To overwrite them with the planned configuration, use --force."
		} else {
			continue
		}
		d := diag.Errorf("%s", summary)
		d[0].Detail = detail
		d[0].Paths = []*structpath.PathNode{path}
		d[0].Locations = b.Config.GetLocationsOf(path)
		diags = diags.Extend(d)
	}
	return diags
}
