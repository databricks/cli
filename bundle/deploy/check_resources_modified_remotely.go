package deploy

import (
	"context"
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
		// Removed resources will be destroyed.
		for _, name := range slices.Sorted(maps.Keys(group.Resources)) {
			path := structpath.NewPath(nil, "resources", resourceType, name)
			key := path.String()
			if _, ok := selected[key]; selected != nil && !ok {
				continue
			}
			baseline, deployed := state[key]
			if !deployed {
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
				diags = diags.Extend(diagnostic)
				continue
			}
			diags = diags.Extend(checkEtagConsent(b, path, baseline.ETag, etag, m.isPlan))
		}
	}
	return diags
}

// checkEtagConsent reports a deployed resource whose remote etag is not the one the last
// deployment recorded. State without an etag (see migrate.SeedState) has nothing to compare
// with, so it is reported too: skipping it would overwrite a remote edit silently.
func checkEtagConsent(b *bundle.Bundle, path *structpath.PathNode, baseline, etag string, isPlan bool) diag.Diagnostics {
	if b.Config.Bundle.Force || baseline == etag {
		return nil
	}
	resourceType := config.GetResourceTypeFromKey(path.String())
	kind := strings.ReplaceAll(config.SupportedResources()[resourceType].SingularName, "_", " ")
	name, _ := path.StringKey()
	summary := fmt.Sprintf("%s %q has been modified remotely", kind, name)
	reason := fmt.Sprintf(""+
		"This %s has been modified remotely since the last bundle deployment.\n"+
		"These modifications are untracked and will be overwritten on deploy.\n", kind)
	if baseline == "" {
		summary = fmt.Sprintf("%s %q may have been modified remotely", kind, name)
		reason = fmt.Sprintf(""+
			"The deployment state has no etag for this %s, so modifications made to it\n"+
			"remotely cannot be detected and will be overwritten on deploy.\n", kind)
	}
	var diagnostic diag.Diagnostics
	if isPlan {
		diagnostic = diag.Warningf("%s", summary)
	} else {
		diagnostic = diag.Errorf("%s", summary)
	}
	diagnostic[0].Detail = reason + fmt.Sprintf(""+
		"\n"+
		"Make sure that the local %s definition matches what you intend to deploy\n"+
		"before proceeding with the deployment.\n"+
		"\n"+
		"To overwrite the remote changes with your local version, use --force.\n"+
		"The remote modifications will be lost.", kind) + agent.AgentNotice()
	diagnostic[0].Paths = []*structpath.PathNode{path}
	diagnostic[0].Locations = b.Config.GetLocationsOf(path)
	return diagnostic
}
