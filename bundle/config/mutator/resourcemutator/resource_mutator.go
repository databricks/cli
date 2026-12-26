package resourcemutator

import (
	"context"

	"github.com/databricks/cli/bundle/config/mutator"
	"github.com/databricks/cli/bundle/config/rules"
	"github.com/databricks/cli/bundle/config/validate"

	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/cli/libs/structs/structpath"

	"github.com/databricks/cli/bundle"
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

		// The rules of bundle/config/rules/presets.go apply the presets before the defaults below, so
		// they run first, and see only the resources of this selection. The last two steps are plain
		// Go, for the reasons given in that file.
		bundle.RulesStep("rules.Presets", rules.Presets),
		bundle.RulesStep("rules.PresetTitles", rules.PresetTitles),
		bundle.RulesStep("rules.TriggerPauseStatus", rules.TriggerPauseStatus),
	)

	if logdiag.HasError(ctx) {
		return
	}

	// Set the default values of resource fields that are not set.
	if err := applyResourceDefaults(b); err != nil {
		logdiag.LogError(ctx, err)
	}
	if logdiag.HasError(ctx) {
		return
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

		// Reads and updates (typed): resources.jobs.*.{tasks[*],job_clusters[*]}.new_cluster, resources.clusters.*
		// Updates (typed): the same paths: instance pool fixups of the cluster specs
		// Reads (typed): resources.model_serving_endpoints.*.config.{served_models,served_entities}
		// Validates: Cannot use both served_models and served_entities at the same time
		// Updates (typed): resources.model_serving_endpoints.*.config.served_entities (converts served_models to served_entities)
		// Updates (typed): resources.model_serving_endpoints.*.config.served_entities[*].workload_size (sets default "Small" if not specified)
		// Drops: resources.model_serving_endpoints.*.config.served_models (after conversion)
		bundle.RulesStep("rules.Fixups", rules.Fixups),
	)
}

// NormalizeAndInitializeResources initializes and normalizes specified resources,
// and should be used by mutators after they have added resources.
func NormalizeAndInitializeResources(
	ctx context.Context,
	b *bundle.Bundle,
	addedResources ResourceKeySet,
) {
	applyToSelectedResources(b, addedResources, func() {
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
	applyToSelectedResources(b, updatedResources, func() {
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
func applyToSelectedResources(b *bundle.Bundle, resourceKeys ResourceKeySet, apply func()) {
	if resourceKeys.IsEmpty() {
		return
	}

	applyToResources(b, resourceKeys, apply)
}

// applyToResources is applyToSelectedResources without the early return for an
// empty selection: apply still runs, and only its changes to resources are kept.
func applyToResources(b *bundle.Bundle, resourceKeys ResourceKeySet, apply func()) {
	restore := selectResources(b, resourceKeys)
	apply()

	// Merge back even if apply failed: commands such as "bundle validate --output json"
	// still print the configuration, which must include the resources not selected here.
	restore()
}

// selectResources removes all resources except the ones in resourceKeys from the bundle
// configuration. It returns a function that restores the removed resources: it puts the
// configuration back to what it was before, except for the selected resources, which take
// the values they have at that point. Any other changes to the configuration are discarded.
func selectResources(b *bundle.Bundle, resourceKeys ResourceKeySet) func() {
	// A shallow copy of the configuration: the resources maps are replaced below, not
	// modified, so the copy keeps all resources.
	snapshot := b.Config
	b.Config.Resources = b.Config.Resources.Select(resourceKeys)

	return func() {
		updated := b.Config
		b.Config = snapshot

		var paths []*structpath.PathNode
		for resourceType, names := range resourceKeys {
			for name := range names {
				// Keep the resource that was updated, it may have more than the configuration describes.
				if !b.Config.Resources.CopyResource(&updated.Resources, resourceType, name) {
					continue
				}
				paths = append(paths, structpath.NewPath(nil, "resources", resourceType, name))
			}
		}
		b.Config.CopyMetadata(&updated, paths...)
	}
}
