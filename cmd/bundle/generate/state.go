package generate

import (
	"context"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/deploy/terraform"
	"github.com/databricks/cli/bundle/statemgmt"
	"github.com/databricks/cli/cmd/bundle/utils"
	"github.com/databricks/cli/libs/logdiag"
)

// loadStateForGenerate loads the deployment state that utils.ProcessBundleRet pulled into
// the bundle, for the resource-key paths of "generate dashboard" and "generate genie-space".
// ProcessBundleRet runs with AlwaysPull but without InitIDs: InitIDs also reads the
// deployment history from the service, which generate does not need.
// Errors are reported through logdiag; callers check logdiag.HasError.
func loadStateForGenerate(ctx context.Context, b *bundle.Bundle, stateDesc *statemgmt.StateDesc) {
	var state statemgmt.ExportedResourcesMap
	if stateDesc.Engine.IsDirect() {
		if err := utils.OpenDirectStateForRead(ctx, b, stateDesc); err != nil {
			logdiag.LogError(ctx, err)
			return
		}
		state = b.DeploymentBundle.ExportState(ctx)
	} else {
		var err error
		state, err = terraform.ParseResourcesState(ctx, b)
		if err != nil {
			logdiag.LogError(ctx, err)
			return
		}
	}

	bundle.ApplySeqContext(ctx, b, statemgmt.Load(state))
}
