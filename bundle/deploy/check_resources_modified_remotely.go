package deploy

import (
	"context"
	"maps"
	"slices"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/libs/agent"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/databricks-sdk-go/apierr"
)

type checkResourcesModifiedRemotely struct {
	isPlan bool
}

func (*checkResourcesModifiedRemotely) Name() string {
	return "CheckResourcesModifiedRemotely"
}

func CheckResourcesModifiedRemotely(isPlan bool) *checkResourcesModifiedRemotely {
	return &checkResourcesModifiedRemotely{isPlan: isPlan}
}

func (m *checkResourcesModifiedRemotely) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	if b.Config.Bundle.Force {
		return nil
	}

	var diags diag.Diagnostics
	for _, group := range b.Config.Resources.AllResources() {
		resourceType := group.Description.PluralName
		if len(group.Resources) == 0 || !dresources.GetResourceConfig(resourceType).RequireEtag {
			continue
		}
		state := b.DeploymentBundle.ExportState(ctx)
		adapter, err := dresources.NewAdapter(dresources.SupportedResources[resourceType], resourceType, b.WorkspaceClient(ctx))
		if err != nil {
			diags = diags.Extend(diag.FromErr(err))
			continue
		}
		for _, name := range slices.Sorted(maps.Keys(group.Resources)) {
			path := structpath.NewPath(nil, "resources", resourceType, name)
			key := path.String()
			baseline := state[key]
			if baseline.ETag == "" {
				continue
			}
			remote, err := adapter.DoRead(ctx, baseline.ID)
			if apierr.IsMissing(err) {
				continue
			}
			if err != nil {
				diagnostic := diag.Errorf("failed to get %s: %v", key, err)
				diagnostic[0].Paths = []*structpath.PathNode{path}
				diagnostic[0].Locations = b.Config.GetLocationsOf(path)
				diags = diags.Extend(diagnostic)
				continue
			}
			etag, err := dresources.RemoteEtag(remote)
			if err != nil {
				diagnostic := diag.Errorf("failed to read remote etag for %s: %v", key, err)
				diagnostic[0].Paths = []*structpath.PathNode{path}
				diagnostic[0].Locations = b.Config.GetLocationsOf(path)
				diags = diags.Extend(diagnostic)
				continue
			}
			diags = diags.Extend(checkEtagConsent(b, path, baseline.ETag, etag, m.isPlan))
		}
	}
	return diags
}

func checkEtagConsent(b *bundle.Bundle, path *structpath.PathNode, baseline, etag string, isPlan bool) diag.Diagnostics {
	if b.Config.Bundle.Force || baseline == "" || baseline == etag {
		return nil
	}
	var diagnostic diag.Diagnostics
	if isPlan {
		diagnostic = diag.Warningf("%s has been modified remotely since the last bundle deployment", path)
	} else {
		diagnostic = diag.Errorf("%s has been modified remotely since the last bundle deployment", path)
	}
	diagnostic[0].Detail = "Review the remote changes before deploying. To overwrite them with the planned configuration, use --force." + agent.AgentNotice()
	diagnostic[0].Paths = []*structpath.PathNode{path}
	diagnostic[0].Locations = b.Config.GetLocationsOf(path)
	return diagnostic
}
