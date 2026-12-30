package deploy

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/libs/agent"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/databricks-sdk-go/apierr"
)

// errModifiedRemotely is the cause of a diagnostic for a resource modified in the workspace since the last deploy.
var errModifiedRemotely = errors.New("modified remotely")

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

	var groups []config.ResourceGroup
	for _, group := range b.Config.Resources.AllResources() {
		resourceType := group.Description.PluralName
		if len(group.Resources) > 0 && dresources.GetResourceConfig(resourceType).RequireEtag {
			groups = append(groups, group)
		}
	}
	if len(groups) == 0 {
		return nil
	}

	// A deploy with --select leaves the other resources as they are, so their remote edits are kept.
	var selected map[string]struct{}
	if len(b.Select) > 0 {
		var err error
		selected, err = b.DeploymentBundle.SelectedResourceKeys(ctx, b.WorkspaceClient(ctx), &b.Config, b.Select)
		if err != nil {
			return diag.FromErr(err)
		}
	}

	state := b.DeploymentBundle.ExportState(ctx)
	var diags diag.Diagnostics
	for _, group := range groups {
		resourceType := group.Description.PluralName
		adapter, err := dresources.NewAdapter(dresources.SupportedResources[resourceType], resourceType, b.WorkspaceClient(ctx))
		if err != nil {
			diags = diags.Extend(diag.FromErr(err))
			continue
		}
		// Removed resources will be destroyed; older state may not have a deployment etag.
		for _, name := range slices.Sorted(maps.Keys(group.Resources)) {
			path := structpath.NewPath(nil, "resources", resourceType, name)
			key := path.String()
			if _, ok := selected[key]; selected != nil && !ok {
				continue
			}
			baseline := state[key]
			if baseline.ETag == "" {
				continue
			}
			etag, err := adapter.DoReadEtag(ctx, baseline.ID)
			if apierr.IsMissing(err) {
				// Missing resources follow the normal recreate path.
				continue
			}
			if err != nil {
				kind := strings.ReplaceAll(group.Description.SingularName, "_", " ")
				diagnostic := diag.Errorf("failed to read etag for %s %q", kind, name)
				diagnostic[0].Detail = err.Error()
				diagnostic[0].Paths = []*structpath.PathNode{path}
				diagnostic[0].Locations = b.Config.GetLocationsOf(path)
				// The request failed; the location doesn't make it a configuration error.
				diagnostic[0].Err = err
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
	resourceType := config.GetResourceTypeFromKey(path.String())
	kind := strings.ReplaceAll(config.SupportedResources()[resourceType].SingularName, "_", " ")
	name, _ := path.StringKey()
	var diagnostic diag.Diagnostics
	if isPlan {
		diagnostic = diag.Warningf("%s %q has been modified remotely", kind, name)
	} else {
		diagnostic = diag.Errorf("%s %q has been modified remotely", kind, name)
	}
	diagnostic[0].Detail = fmt.Sprintf(""+
		"This %s has been modified remotely since the last bundle deployment.\n"+
		"These modifications are untracked and will be overwritten on deploy.\n"+
		"\n"+
		"Make sure that the local %s definition matches what you intend to deploy\n"+
		"before proceeding with the deployment.\n"+
		"\n"+
		"To overwrite the remote changes with your local version, use --force.\n"+
		"The remote modifications will be lost.", kind, kind) + agent.AgentNotice()
	diagnostic[0].Paths = []*structpath.PathNode{path}
	diagnostic[0].Locations = b.Config.GetLocationsOf(path)
	// A remote change the deployment would overwrite, not a configuration that does not validate.
	diagnostic[0].Err = errModifiedRemotely
	return diagnostic
}
