package statemgmt

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/statemgmt/resourcestate"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
)

type (
	ExportedResourcesMap = resourcestate.ExportedResourcesMap
	ResourceState        = resourcestate.ResourceState
	LoadMode             int
)

const ErrorOnEmptyState LoadMode = 0

type load struct {
	state ExportedResourcesMap
	modes []LoadMode
}

func (l *load) Name() string {
	return "statemgmt.Load"
}

func (l *load) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	return applyState(ctx, b, l.state, l.modes)
}

// applyState merges the exported resource state into the bundle configuration.
func applyState(ctx context.Context, b *bundle.Bundle, state ExportedResourcesMap, modes []LoadMode) diag.Diagnostics {
	if err := validateLoadedState(state, modes); err != nil {
		return diag.FromErr(err)
	}

	if err := StateToBundle(ctx, state, &b.Config); err != nil {
		return diag.FromErr(err)
	}

	// Load each run's resolved job_id into ResolvedJobID (for the URL only). We
	// leave config's job_id ${resources.jobs.*.id} reference intact so it keeps
	// its plan dependency. Typed-only write, like the dashboard etag below.
	for resourceKey, rstate := range state {
		if !strings.HasPrefix(resourceKey, "resources.job_runs.") || rstate.JobID == 0 {
			continue
		}
		parts := strings.Split(resourceKey, ".")
		if len(parts) != 3 {
			continue
		}

		// A run in state but not config was deleted; skip it.
		jrconfig, ok := b.Config.Resources.JobRuns[parts[2]]
		if !ok {
			continue
		}
		jrconfig.ResolvedJobID = rstate.JobID
	}

	// Load each postgres project's uid (for the URL only).
	for name, pconfig := range b.Config.Resources.PostgresProjects {
		if rstate, ok := state["resources.postgres_projects."+name]; ok {
			pconfig.Uid = rstate.Uid
		}
	}

	// Merge dashboard etags into configuration.
	for resourceKey, dstate := range state {
		// Check if this is a dashboard resource key
		if !strings.HasPrefix(resourceKey, "resources.dashboards.") {
			continue
		}
		// Extract dashboard name from "resources.dashboards.name"
		parts := strings.Split(resourceKey, ".")
		if len(parts) != 3 {
			continue
		}
		dashboardName := parts[2]

		dconfig, ok := b.Config.Resources.Dashboards[dashboardName]

		// Case: A dashboard is defined in state but not in configuration.
		// In this case the dashboard has been deleted and we do not need to load the etag.
		if !ok {
			continue
		}

		dconfig.Etag = dstate.ETag
	}

	return nil
}

// StateToBundle sets the id of every resource that is in the deployment state, adds
// the resources that are only there as deleted, and marks the ones that are only in
// the configuration as created.
func StateToBundle(ctx context.Context, state ExportedResourcesMap, cfg *config.Root) error {
	// The resources block is in the output of "bundle summary" also when the bundle
	// has no resources.
	if err := cfg.MarkWritten(structpath.NewPath(nil, "resources")); err != nil {
		return err
	}

	type groupAndName struct{ group, name string }
	inState := map[groupAndName]bool{}

	for resourceKey, attrs := range state {
		// Parse resource key like "resources.jobs.foo" or "resources.jobs.foo.permissions"
		parts := strings.Split(resourceKey, ".")
		if len(parts) < 3 || parts[0] != "resources" {
			continue // Skip invalid resource keys
		}

		groupName := parts[1]
		resourceName := parts[2]

		// Skip permissions for now as they are sub-resources
		if len(parts) > 3 {
			continue
		}

		deployed, created, ok := cfg.Resources.Deployed(groupName, resourceName, true)
		if !ok {
			// A resource type that this version does not know.
			continue
		}
		if deployed.Null {
			return fmt.Errorf("expected a map to index %q, found nil", resourceKey+".id")
		}
		inState[groupAndName{groupName, resourceName}] = true
		if deployed.ID != nil {
			*deployed.ID = attrs.ID
		}
		if created && deployed.ModifiedStatus != nil {
			*deployed.ModifiedStatus = resources.ModifiedStatusDeleted
		}
	}

	var err error
	cfg.Resources.AllDeployed(func(group, name string, deployed config.DeployedResource) {
		if deployed.Null {
			err = errors.New(`expected a map to index "modified_status", found nil`)
			return
		}
		if inState[groupAndName{group, name}] || deployed.ModifiedStatus == nil {
			return
		}
		if (deployed.ID == nil || *deployed.ID == "") && *deployed.ModifiedStatus == "" {
			*deployed.ModifiedStatus = resources.ModifiedStatusCreated
		}
	})
	return err
}

func validateLoadedState(state ExportedResourcesMap, modes []LoadMode) error {
	if len(state) == 0 && slices.Contains(modes, ErrorOnEmptyState) {
		return errors.New("resource not found or not yet deployed. Did you forget to run 'databricks bundle deploy'?")
	}
	return nil
}

// Load returns a mutator that merges the provided resource state into the bundle configuration.
func Load(state ExportedResourcesMap, modes ...LoadMode) bundle.Mutator {
	return &load{state: state, modes: modes}
}
