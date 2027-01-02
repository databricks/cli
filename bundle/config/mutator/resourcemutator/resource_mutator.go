package resourcemutator

import (
	"context"
	"errors"
	"fmt"

	"github.com/databricks/cli/bundle/config/mutator"
	"github.com/databricks/cli/bundle/config/validate"

	"github.com/databricks/cli/libs/dyn/merge"
	"github.com/databricks/cli/libs/logdiag"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/dyn"
)

// When a new resource is added to configuration, we apply bundle
// settings and defaults to it. Initialization is applied only once.
//
// If bundle is modified outside of 'resources' section, these changes are discarded.
func applyInitializeMutators(ctx context.Context, b *bundle.Bundle) {
	bundle.ApplySeqContext(
		ctx,
		b,
		// Reads (typed): b.Config.RunAs, b.Config.Workspace.CurrentUser (validates run_as configuration)
		// Reads (dynamic): run_as (checks if run_as is specified)
		// Updates (typed): b.Config.Resources.Jobs[].RunAs (sets job run_as fields to bundle run_as; only if Experimental.UseLegacyRunAs is set)
		// Updates (typed): range b.Config.Resources.Pipelines[].Permissions (set permission based on bundle run_as; only if Experimental.UseLegacyRunAs is set)
		SetRunAs(),

		// Reads (typed): b.Config.Bundle.{Mode,ClusterId} (checks mode and cluster ID settings)
		// Reads (env): DATABRICKS_CLUSTER_ID (environment variable for backward compatibility)
		// Reads (typed): b.Config.Resources.Jobs.*.Tasks.*.ForEachTask
		// Updates (typed): b.Config.Bundle.ClusterId (sets from environment if in development mode)
		// Updates (typed): b.Config.Resources.Jobs.*.Tasks.*.{NewCluster,ExistingClusterId,JobClusterKey,EnvironmentKey} (replaces compute settings with specified cluster ID)
		// OR corresponding fields on ForEachTask if that is present
		// Overrides job compute settings with a specified cluster ID for development or testing
		OverrideCompute(),

		// ApplyPresets should have more priority than defaults below, so it should be run first
		ApplyPresets(),
	)

	if logdiag.HasError(ctx) {
		return
	}

	defaults := []struct {
		pattern string
		value   any
	}{
		{"resources.dashboards.*.parent_path", b.Config.Workspace.ResourcePath},
		{"resources.dashboards.*.embed_credentials", false},
		{"resources.genie_spaces.*.parent_path", b.Config.Workspace.ResourcePath},
		{"resources.genie_agents.*.parent_path", b.Config.Workspace.ResourcePath},
		{"resources.volumes.*.volume_type", "MANAGED"},

		{"resources.alerts.*.parent_path", b.Config.Workspace.ResourcePath},

		// Jobs:

		// The defaults are the same as for terraform provider latest version (v1.75.0)
		// https://github.com/databricks/terraform-provider-databricks/blob/v1.75.0/jobs/resource_job.go#L532
		{"resources.jobs.*.name", "Untitled"},
		{"resources.jobs.*.max_concurrent_runs", 1},
		{"resources.jobs.*.schedule.pause_status", "UNPAUSED"},
		{"resources.jobs.*.trigger.pause_status", "UNPAUSED"},
		{"resources.jobs.*.continuous.pause_status", "UNPAUSED"},

		// Enable queueing for jobs by default, following the behavior from API 2.2+.
		// As of 2024-04, we're still using API 2.1 which has queueing disabled by default.
		{"resources.jobs.*.queue", map[string]dyn.Value{
			"enabled": dyn.V(true),
		}},

		// https://github.com/databricks/terraform-provider-databricks/blob/v1.75.0/clusters/resource_cluster.go
		{"resources.jobs.*.job_clusters[*].new_cluster.workload_type.clients.notebooks", true},
		{"resources.jobs.*.job_clusters[*].new_cluster.workload_type.clients.jobs", true},

		// Pipelines (same as terraform)
		// https://github.com/databricks/terraform-provider-databricks/blob/v1.75.0/pipelines/resource_pipeline.go#L253
		{"resources.pipelines.*.edition", "ADVANCED"},
		{"resources.pipelines.*.channel", "CURRENT"},

		// SqlWarehouses (same as terraform)
		// https://github.com/databricks/terraform-provider-databricks/blob/v1.75.0/sql/resource_sql_endpoint.go#L59
		{"resources.sql_warehouses.*.auto_stop_mins", 120},
		{"resources.sql_warehouses.*.enable_photon", true},
		{"resources.sql_warehouses.*.max_num_clusters", 1},
		{"resources.sql_warehouses.*.spot_instance_policy", "COST_OPTIMIZED"},

		// Apps:
		{"resources.apps.*.description", ""},

		// Clusters (same as terraform)
		// https://github.com/databricks/terraform-provider-databricks/blob/v1.75.0/clusters/resource_cluster.go#L315
		{"resources.clusters.*.autotermination_minutes", 60},
		{"resources.clusters.*.workload_type.clients.notebooks", true},
		{"resources.clusters.*.workload_type.clients.jobs", true},
	}

	for _, defaultDef := range defaults {
		bundle.SetDefault(ctx, b, defaultDef.pattern, defaultDef.value)
		if logdiag.HasError(ctx) {
			return
		}
	}

	bundle.ApplySeqContext(ctx, b,
		// Reads (typed): b.Config.Resources.Dashboards (checks dashboard configurations)
		// Updates (typed): b.Config.Resources.Dashboards[].ParentPath (ensures /Workspace prefix is present)
		// Ensures dashboard parent paths have the required /Workspace prefix
		DashboardFixups(),

		// Reads (typed): b.Config.Resources.GenieSpaces (checks genie space configurations)
		// Updates (typed): b.Config.Resources.GenieSpaces[].ParentPath (ensures /Workspace prefix is present)
		// Ensures genie space parent paths have the required /Workspace prefix
		GenieSpaceFixups(),

		// Reads (typed): b.Config.Permissions (validates permission levels)
		// Reads (dynamic): resources.{jobs,pipelines,experiments,models,model_serving_endpoints,dashboards,apps,vector_search_endpoints,...}.*.permissions (reads existing permissions)
		// Updates (dynamic): resources.{jobs,pipelines,experiments,models,model_serving_endpoints,dashboards,apps,vector_search_endpoints,...}.*.permissions (adds permissions from bundle-level configuration)
		// Applies bundle-level permissions to all supported resources
		ApplyBundlePermissions(),

		// Reads (typed): b.Config.Workspace.CurrentUser.UserName (gets current user name)
		// Updates (dynamic): resources.*.*.permissions
		FixPermissions(),
	)
}

// Normalization is applied multiple times if resource is modified during initialization
//
// If bundle is modified outside of 'resources' section, these changes are discarded.
func applyNormalizeMutators(ctx context.Context, b *bundle.Bundle) {
	bundle.ApplySeqContext(
		ctx,
		b,

		// Reads (dynamic): resources.* (strings), variables.*.value, workspace.*_path
		// Warns about "/Workspace" in front of references to paths that already start with it.
		// For resources added or changed by Python, right before their references resolve.
		// Static resources come here too, but with their references already resolved,
		// so they are not warned about twice.
		mutator.WarnDoubledWorkspacePrefixInResources(),

		// Record on_value_change expressions before variable resolution replaces them.
		mutator.SnapshotJobRunValueTriggers(),

		// Reads (dynamic): * (strings) (searches for variable references in string values)
		// Updates (dynamic): resources.* (strings) (resolves variable references to their actual values)
		// Resolves variable references in 'resources' using bundle, workspace, and variables prefixes
		mutator.ResolveVariableReferencesOnlyResources(),
		mutator.RecordJobRunValueTriggers(),

		// Reads (dynamic): resources.pipelines.*.libraries (checks for notebook.path and file.path fields)
		// Updates (dynamic): resources.pipelines.*.libraries (expands glob patterns in path fields to multiple library entries)
		// Expands glob patterns in pipeline library paths to include all matching files
		ExpandPipelineGlobPaths(),

		// Reads (typed): resources.materialization_sets.*.materialized_features
		// Rejects a set listing two materialized features with the same member key
		NormalizeMaterializationSetMaterializedFeatureMembers(),

		// Reads (dynamic): resources.jobs.*.job_clusters (reads job clusters to merge)
		// Updates (dynamic): resources.jobs.*.job_clusters (merges job clusters with the same job_cluster_key)
		MergeJobClusters(),

		// Reads (dynamic): resources.jobs.*.parameters (reads job parameters to merge)
		// Updates (dynamic): resources.jobs.*.parameters (merges job parameters with the same name)
		MergeJobParameters(),

		// Reads (dynamic): resources.jobs.*.tasks (reads job tasks to merge)
		// Updates (dynamic): resources.jobs.*.tasks (merges job tasks with the same task_key)
		MergeJobTasks(),

		// Reads (dynamic): resources.pipelines.*.clusters (reads pipeline clusters to merge)
		// Updates (dynamic): resources.pipelines.*.clusters (merges pipeline clusters with the same label)
		MergePipelineClusters(),

		// Reads (dynamic): resources.{clusters,jobs,pipelines}.** (cluster specs)
		// Warns about num_workers: 0 on a cluster that is not configured as single-node.
		// Runs after the merges above, so a target override that sets only num_workers is checked
		// together with the policy_id of the cluster it overrides, and before JobClustersFixups,
		// which defaults num_workers to 0 on job clusters that leave it unset.
		validate.SingleNodeCluster(),

		// Reads (dynamic): resources.apps.*.resources (reads app resources to merge)
		// Updates (dynamic): resources.apps.*.resources (merges app resources with the same name)
		MergeApps(),

		// Reads (dynamic): resources.{catalogs,schemas,external_locations,volumes,registered_models,vector_search_indexes}.*.grants
		// Updates (dynamic): same paths — merges grant entries by principal and deduplicates privileges
		MergeGrants(),

		// Reads (typed): resources.{volumes,registered_models,pipelines,quality_monitors,model_serving_endpoints}.*.{catalog_name,schema_name,...}
		// Updates (typed): same paths — converts implicit schema/catalog references to explicit ${resources.schemas/catalogs.<key>.name} syntax
		// Also updates: resources.schemas.*.catalog_name (catalog dependency for schemas)
		// Translates implicit schema and catalog references across all UC resources to explicit syntax to capture dependencies
		CaptureUCDependencies(),

		// Reads (dynamic): resources.dashboards.*.file_path
		// Updates (dynamic): resources.dashboards.*.serialized_dashboard
		// Drops (dynamic): resources.dashboards.*.file_path
		ConfigureDashboardSerializedDashboard(),

		// Reads (dynamic): resources.genie_spaces.*.file_path
		// Updates (dynamic): resources.genie_spaces.*.serialized_space
		ConfigureGenieSpaceSerializedSpace(),

		// Reads (dynamic): resources.cluster_policies.*.definition
		// Updates (dynamic): resources.cluster_policies.*.definition (inline YAML -> JSON string)
		ConfigureClusterPolicyDefinition(),

		// Reads (typed): resources.alerts.*.file_path
		// Updates (typed): resources.alerts.* (loads alert configuration from .dbalert.json file)
		mutator.LoadDBAlertFiles(),

		// Reads and updates (typed): resources.jobs.*.**
		JobClustersFixups(),
		ClusterFixups(),

		// Reads (typed): resources.model_serving_endpoints.*.config.{served_models,served_entities}
		// Validates: Cannot use both served_models and served_entities at the same time
		// Updates (typed): resources.model_serving_endpoints.*.config.served_entities (converts served_models to served_entities)
		// Updates (typed): resources.model_serving_endpoints.*.config.served_entities[*].workload_size (sets default "Small" if not specified)
		// Drops: resources.model_serving_endpoints.*.config.served_models (after conversion)
		ModelServingEndpointFixups(),
	)
}

// NormalizeAndInitializeResources initializes and normalizes specified resources,
// and should be used by mutators after they have added resources.
func NormalizeAndInitializeResources(
	ctx context.Context,
	b *bundle.Bundle,
	addedResources ResourceKeySet,
) {
	applyToSelectedResources(ctx, b, addedResources, func() {
		normalizeAndInitialize(ctx, b)
	})
}

func normalizeAndInitialize(ctx context.Context, b *bundle.Bundle) {
	applyNormalizeMutators(ctx, b)
	if logdiag.HasError(ctx) {
		return
	}

	applyInitializeMutators(ctx, b)
}

// NormalizeResources normalizes resources specified resources,
// and should be used by mutators after they have updated resources.
func NormalizeResources(
	ctx context.Context,
	b *bundle.Bundle,
	updatedResources ResourceKeySet,
) {
	applyToSelectedResources(ctx, b, updatedResources, func() {
		applyNormalizeMutators(ctx, b)
		if logdiag.HasError(ctx) {
			return
		}

		// Permissions added to an existing resource by a Python mutator must still get the
		// deploying user as IS_OWNER, otherwise the Permissions API rejects the PUT with
		// "must have exactly one owner" (#5682). FixPermissions is idempotent, so re-running
		// it on resources that already have an owner is a no-op. ApplyBundlePermissions is
		// intentionally not re-run here: it is not idempotent (it appends bundle-level
		// permissions) and already ran for these resources in ProcessStaticResources.
		bundle.ApplyContext(ctx, b, FixPermissions())
	})
}

// applyToSelectedResources runs apply on a configuration that has only the given
// resources, then merges them back into the full configuration.
func applyToSelectedResources(
	ctx context.Context,
	b *bundle.Bundle,
	resourceKeys ResourceKeySet,
	apply func(),
) {
	if resourceKeys.IsEmpty() {
		return
	}

	applyToResources(ctx, b, resourceKeys, apply)
}

// applyToResources is applyToSelectedResources without the early return for an
// empty selection: apply still runs, and only its changes to resources are kept.
func applyToResources(
	ctx context.Context,
	b *bundle.Bundle,
	resourceKeys ResourceKeySet,
	apply func(),
) {
	var snapshot dyn.Value

	err := b.Config.Mutate(func(root dyn.Value) (dyn.Value, error) {
		snapshot = root

		return selectResources(root, resourceKeys)
	})
	if err != nil {
		logdiag.LogError(ctx, fmt.Errorf("failed to select resources: %w", err))
		return
	}

	apply()

	// Merge back even if apply failed: commands such as "bundle validate --output json"
	// still print the configuration, which must include the resources not selected here.
	// Callers run inside a mutator, so the merge runs as a nested one: entering it syncs
	// typed changes made by the last mutator of apply; after an error, no later mutator does.
	bundle.ApplyFuncContext(ctx, b, func(ctx context.Context, b *bundle.Bundle) {
		err := b.Config.Mutate(func(root dyn.Value) (dyn.Value, error) {
			return mergeResources(root, snapshot)
		})
		if err != nil {
			logdiag.LogError(ctx, fmt.Errorf("failed to merge resources: %w", err))
		}
	})
}

// selectResources returns bundle configuration with resources only present in resourcePaths.
func selectResources(root dyn.Value, resourcePaths ResourceKeySet) (dyn.Value, error) {
	resourcesKeyString := "resources"
	resourcesPath := dyn.NewPath(dyn.Key(resourcesKeyString))

	newRoot := root
	var err error

	// remove resource types that are not in resourcePaths
	newRoot, err = dyn.MapByPath(
		newRoot,
		resourcesPath,
		func(p dyn.Path, resources dyn.Value) (dyn.Value, error) {
			return merge.Select(resources, resourcePaths.Types())
		},
	)
	if err != nil {
		return dyn.InvalidValue, err
	}

	// for each resource type, remove resources by name
	for _, resourceType := range resourcePaths.Types() {
		resourceTypePath := resourcesPath.Append(dyn.Key(resourceType))

		newRoot, err = dyn.MapByPath(
			newRoot,
			resourceTypePath,
			func(p dyn.Path, resource dyn.Value) (dyn.Value, error) {
				return merge.Select(resource, resourcePaths.Names(resourceType))
			},
		)
		if err != nil {
			return dyn.InvalidValue, err
		}
	}

	return newRoot, err
}

// mergeResources returns bundle configuration by merging all resources from src into dst,
// overriding existing resources if they exist.
func mergeResources(src, dst dyn.Value) (dyn.Value, error) {
	resourcesKey := dyn.Key("resources")

	newDst := dst

	// merge 'resources.<type>.<name>'
	_, err := dyn.MapByPattern(
		src,
		dyn.NewPattern(resourcesKey, dyn.AnyKey(), dyn.AnyKey()),
		func(path dyn.Path, v dyn.Value) (dyn.Value, error) {
			// if parent 'resources.<type>' doesn't exist, handle it on the next pass
			updated, _ := dyn.SetByPath(newDst, path, v)
			if !updated.IsValid() {
				return v, nil
			} else {
				newDst = updated
			}

			return v, nil
		},
	)
	if err != nil {
		return newDst, err
	}

	// merge 'resources.<type>'
	_, err = dyn.MapByPattern(
		src,
		dyn.NewPattern(resourcesKey, dyn.AnyKey()),
		func(path dyn.Path, v dyn.Value) (dyn.Value, error) {
			// if already exists, we already handled it in the previous pass
			existing, _ := dyn.GetByPath(newDst, path)
			if existing.IsValid() {
				return v, nil
			}

			// if parent 'resources' doesn't exist, handle it on the next pass
			updated, _ := dyn.SetByPath(newDst, path, v)
			if !updated.IsValid() {
				return v, nil
			} else {
				newDst = updated
				return v, nil
			}
		},
	)
	if err != nil {
		return newDst, err
	}

	// merge 'resources'
	_, err = dyn.MapByPattern(
		src,
		dyn.NewPattern(resourcesKey),
		func(path dyn.Path, v dyn.Value) (dyn.Value, error) {
			// if already exists, we already handled it in the previous pass
			existing, _ := dyn.GetByPath(newDst, path)
			if existing.IsValid() {
				return v, nil
			}

			updated, _ := dyn.SetByPath(newDst, path, v)
			if !updated.IsValid() {
				return v, errors.New("failed to update resources")
			} else {
				newDst = updated
				return v, nil
			}
		},
	)
	if err != nil {
		return newDst, err
	}

	return newDst, nil
}
