package rules

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/mutator"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/config/validate"
	"github.com/databricks/cli/bundle/config/variable"
	"github.com/databricks/cli/bundle/libraries"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/patchwheel"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structvar"
	"github.com/databricks/cli/libs/utils"
	"github.com/databricks/cli/libs/vfs"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/databricks/databricks-sdk-go/service/compute"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/databricks/databricks-sdk-go/service/ml"
	"github.com/databricks/databricks-sdk-go/service/pipelines"
	"github.com/databricks/databricks-sdk-go/service/serving"
	"github.com/databricks/databricks-sdk-go/service/sql"
	"github.com/databricks/databricks-sdk-go/service/zeroops"
	"golang.org/x/mod/semver"
)

// The rules of resources that are not presets: fixups, and checks of keys and fields.

// clusterOverride is the cluster that every task with compute runs on: --cluster-id, or for
// historical reasons DATABRICKS_CLUSTER_ID in a development target. That variable is sometimes set
// by accident, so using it is logged; outside development it turns the override off, --cluster-id
// too (clusterOverrideWarnings). bundle.cluster_id keeps the value of the configuration.
func clusterOverride(
	ctx context.Context,
	clusterID string, // bundle.cluster_id
	clusterIDEnv string, // env.DATABRICKS_CLUSTER_ID
	mode config.Mode, // bundle.mode
) string {
	switch {
	case clusterIDEnv == "":
		return clusterID
	case mode != config.Development:
		return ""
	}
	cmdio.LogString(ctx, "Setting a cluster override because DATABRICKS_CLUSTER_ID is set. It is recommended to use --cluster-id instead, which works in any target mode.")
	return clusterIDEnv
}

func checkClusterIDEnvIgnored(
	clusterIDEnv string, // env.DATABRICKS_CLUSTER_ID
	mode config.Mode, // bundle.mode
) diag.Diagnostics {
	if clusterIDEnv == "" || mode == config.Development {
		return nil
	}
	return warning("The DATABRICKS_CLUSTER_ID variable is set but is ignored since the current target does not use 'mode: development'", "")
}

// Overriding compute for production works, but is not recommended. With DATABRICKS_CLUSTER_ID set,
// checkClusterIDEnvIgnored warns instead, as the override is then off.
func checkProductionClusterOverride(
	_ string, // bundle.cluster_id
	clusterIDEnv string, // env.DATABRICKS_CLUSTER_ID
	mode config.Mode, // bundle.mode
) diag.Diagnostics {
	if mode != config.Production || clusterIDEnv != "" {
		return nil
	}
	return warning("Setting a cluster override for a target that uses 'mode: production' is not recommended", "It is recommended to always use the same compute for production target for consistency.")
}

func rewriteTaskCompute(
	task *jobs.Task, // resources.jobs.*.tasks[*]
	clusterOverride string,
) {
	if clusterOverride == "" {
		return
	}
	if task.ForEachTask != nil {
		task = &task.ForEachTask.Task
	}
	if task.NewCluster != nil || task.ExistingClusterId != "" || task.EnvironmentKey != "" || task.JobClusterKey != "" {
		task.NewCluster = nil
		task.JobClusterKey = ""
		task.EnvironmentKey = ""
		task.ExistingClusterId = clusterOverride
	}
}

// The backend treats a task as git-sourced only when its source is GIT, not when the job has a
// git_source, so the repo-relative paths of such a job are rejected without it. Each task block
// that takes a source gets GIT unless the user wrote one, an empty one too. These run in Final,
// after the Python code, so that Python does not see the value. A task has one task type, which
// the API requires, so each block is decided on its own.

// gitTaskSource is the source of a task block: GIT for a git_source job's block that has none.
func gitTaskSource(source jobs.Source, written, hasGitSource bool) jobs.Source {
	if !hasGitSource || written || source != "" {
		return source
	}
	return jobs.SourceGit
}

// The blocks whose source the user can write as empty: those with a ForceSendFields.
//
//spec:final
func setTaskSourceWritten(
	source jobs.Source, // resources.jobs.*.tasks[*].{dbt_task.source, gen_ai_compute_task.source, notebook_task.source, for_each_task.task.dbt_task.source, for_each_task.task.gen_ai_compute_task.source, for_each_task.task.notebook_task.source}
	written bool, // written
	hasGitSource bool, // presence(resources.jobs.*.git_source)
) (
	taskSource jobs.Source, // resources.jobs.*.tasks[*].{dbt_task.source, gen_ai_compute_task.source, notebook_task.source, for_each_task.task.dbt_task.source, for_each_task.task.gen_ai_compute_task.source, for_each_task.task.notebook_task.source}
) {
	return gitTaskSource(source, written, hasGitSource)
}

// spark_python_task and sql_task.file have no ForceSendFields: an empty source there is no source,
// whatever the user wrote.
//
//spec:final
func setTaskSource(
	source jobs.Source, // resources.jobs.*.tasks[*].{spark_python_task.source, sql_task.file.source, for_each_task.task.spark_python_task.source, for_each_task.task.sql_task.file.source}
	hasGitSource bool, // presence(resources.jobs.*.git_source)
) (
	taskSource jobs.Source, // resources.jobs.*.tasks[*].{spark_python_task.source, sql_task.file.source, for_each_task.task.spark_python_task.source, for_each_task.task.sql_task.file.source}
) {
	return gitTaskSource(source, false, hasGitSource)
}

// Copied from
// https://github.com/databricks/terraform-provider-databricks/blob/a8c92bb/clusters/resource_cluster.go
// https://github.com/databricks/terraform-provider-databricks/blob/a8c92bb/clusters/clusters_api.go#L440
func rewriteInstancePool(
	value *compute.ClusterSpec, // resources.{jobs.*.tasks[*].new_cluster, jobs.*.job_clusters[*].new_cluster, clusters.*}
) {
	// Instance profile id does not exist or not set
	if value.InstancePoolId == "" {
		// Worker must use an instance pool if driver uses an instance pool,
		// therefore empty the computed value for driver instance pool.
		value.DriverInstancePoolId = ""
		return
	}
	if value.AwsAttributes != nil {
		// Reset AwsAttributes
		value.AwsAttributes = &compute.AwsAttributes{InstanceProfileArn: value.AwsAttributes.InstanceProfileArn}
	}
	if value.AzureAttributes != nil {
		value.AzureAttributes = &compute.AzureAttributes{}
	}
	if value.GcpAttributes != nil {
		value.GcpAttributes = &compute.GcpAttributes{GoogleServiceAccount: value.GcpAttributes.GoogleServiceAccount}
	}
	value.EnableElasticDisk = false
	value.NodeTypeId = ""
	value.DriverNodeTypeId = ""
}

// A job cluster without autoscale sends num_workers, also when it is 0. Copied from
// https://github.com/databricks/terraform-provider-databricks/blob/a8c92bb130def431b3fadd9fd533c463e8d4813b/jobs/resource_job.go#L1016
func setJobClusterNumWorkers(
	numWorkers int, // resources.jobs.*.job_clusters[*].new_cluster.num_workers
	hasAutoscale bool, // presence(resources.jobs.*.job_clusters[*].new_cluster.autoscale)
	written bool, // written
) (
	workers int, // resources.jobs.*.job_clusters[*].new_cluster.num_workers
	present bool,
) {
	return numWorkers, numWorkers != 0 || written || !hasAutoscale
}

// served_models is deprecated, and an endpoint must not set it with served_entities. The check
// reads the block as written, before servedModelsToEntities converts it.
func checkServedModels(
	config *serving.EndpointCoreConfigInput, // resources.model_serving_endpoints.*.config@defaulted
	path *structpath.PathNode,
) diag.Diagnostics {
	switch {
	case len(config.ServedModels) == 0:
		return nil
	case len(config.ServedEntities) > 0:
		return failure("Cannot use both served_models and served_entities", "Model serving endpoint cannot specify both served_models and served_entities at the same time.")
	}
	d := warning("Using served_models is deprecated", "The served_models field is deprecated. Please use served_entities instead.")
	d[0].Paths = []*structpath.PathNode{structpath.NewPath(path, "served_models")}
	return d
}

// served_models is a deprecated field: its entries become served_entities, which the deployment
// plan reads instead. An endpoint that sets both is an error, and is left as it is.
func rewriteServedModelsToEntities(
	value *serving.EndpointCoreConfigInput, // resources.model_serving_endpoints.*.config
) {
	if len(value.ServedModels) == 0 || len(value.ServedEntities) > 0 {
		return
	}
	value.ServedEntities = make([]serving.ServedEntityInput, len(value.ServedModels))
	for i, model := range value.ServedModels {
		value.ServedEntities[i] = servedModelToServedEntity(model)
	}
	value.ServedModels = nil
}

func servedModelToServedEntity(model serving.ServedModelInput) serving.ServedEntityInput {
	return serving.ServedEntityInput{
		// served_models does not support ExternalModel, so we set ExternalModel to nil
		ExternalModel: nil,

		EntityName:                model.ModelName,
		EntityVersion:             model.ModelVersion,
		EnvironmentVars:           model.EnvironmentVars,
		InstanceProfileArn:        model.InstanceProfileArn,
		MaxProvisionedThroughput:  model.MaxProvisionedThroughput,
		MinProvisionedThroughput:  model.MinProvisionedThroughput,
		Name:                      model.Name,
		ProvisionedModelUnits:     model.ProvisionedModelUnits,
		ScaleToZeroEnabled:        model.ScaleToZeroEnabled,
		WorkloadSize:              model.WorkloadSize,
		WorkloadType:              serving.ServingModelWorkloadType(model.WorkloadType),
		MaxProvisionedConcurrency: model.MaxProvisionedConcurrency,
		MinProvisionedConcurrency: model.MinProvisionedConcurrency,
		ForceSendFields:           utils.FilterFields[serving.ServedEntityInput](model.ForceSendFields),
	}
}

//spec:deprecated resources.pipelines.*.development Use "mode: development" in your databricks.yml instead. See https://docs.databricks.com/dev-tools/bundles/deployment-modes.

// The preset overwrites YAML values with true, so a false here was set by a Python mutator after
// the preset ran. "bundle run" still sends development: true.
func checkPythonDevelopmentFalse(
	development bool, // resources.pipelines.*.development
	_ bool, // presence: a false is what it reports
	preset bool, // presets.pipelines_development
) diag.Diagnostics {
	if development || !preset {
		return nil
	}
	return warning(`The "development: false" set by a Python mutator is ignored when running the pipeline. "bundle run" uses development mode from "mode: development" instead.`,
		`To run this pipeline in production, set "presets.pipelines_development: false" on the target.`)
}

// A list that several files define is merged by the key of its elements: the definitions of one key
// are one element. Job tasks are kept in the order of their keys.
//spec:merge resources.jobs.*.job_clusters job_cluster_key
//spec:merge resources.jobs.*.parameters name
//spec:merge resources.jobs.*.tasks task_key sorted
//spec:merge resources.pipelines.*.clusters label lowercase
//spec:merge resources.{catalogs,schemas,external_locations,secrets,volumes,registered_models,vector_search_indexes}.*.grants principal

// The CLI sets these fields itself: a value in the configuration is an error. The deployment
// blocks come from the CLI, and etags and the idempotency token from the state of the deployment.
//spec:reject resources.{dashboards.*.etag, genie_spaces.*.etag, jobs.*.deployment.deployment_id, jobs.*.deployment.version_id, pipelines.*.deployment.deployment_id, pipelines.*.deployment.version_id, job_runs.*.idempotency_token, internal_immutable_snapshots}

// The telemetry is recorded before the check below reports, as an error of the check ends the run.
//
//spec:output Telemetry.ResourceKeyHasStar
func resourceKeyHasStar(
	resources config.Resources, // resources
) bool {
	for _, group := range resources.AllResources() {
		for key := range group.Resources {
			if strings.Contains(key, "*") {
				return true
			}
		}
	}
	return false
}

// A resource key must not hold "." or "[": the direct engine cannot resolve such a key. Nor "*",
// which is how --select spells a pattern, and with which a reference to the key does not parse.
// The commands that only remove or read a deployment do not check, so that one with such a key
// can still be destroyed, unbound and bound again under a new key.
//
//spec:locations exact
//spec:separate it checks the key of every resource type, not what a resource holds
func checkResourceKey(
	_ bool, // presence(resources.*.*)
	commandVerb string, // b.CommandVerb
	key string,
) diag.Diagnostics {
	if removesOrReads(commandVerb) {
		return nil
	}
	const rename = validate.RenameResourceKeyDetail
	switch {
	case strings.ContainsAny(key, ".["):
		return failure(fmt.Sprintf(`resource key %q must not contain "." or "["`, key), rename)
	case strings.Contains(key, "*"):
		return failure(fmt.Sprintf(`resource key %q contains "*", which is not allowed`, key), rename)
	}
	return nil
}

// removesOrReads reports the commands that only remove or read a deployment. commandVerb is the
// last word of the command (b.CommandVerb).
func removesOrReads(commandVerb string) bool {
	return slices.Contains([]string{"destroy", "unbind", "summary"}, commandVerb)
}

// A library entry sets one of the library types; a typo such as "wheel" for "whl" sets none. The
// API rejects such an entry, and plan matches cluster libraries by their type. An entry written
// whole as a reference is checked where the referenced value is defined. Egg is a library type
// too, though deprecated and not suggested.
//
// The commands that only remove or read a deployment do not check.
func checkLibraryType(
	library compute.Library, // resources.{cluster_policies.*.libraries[*], clusters.*.libraries[*], jobs.*.tasks[*].libraries[*], jobs.*.tasks[*].for_each_task.task.libraries[*]}
	commandVerb string, // b.CommandVerb
	reference string,
) diag.Diagnostics {
	if removesOrReads(commandVerb) || reference != "" || library.Whl != "" || library.Jar != "" || library.Pypi != nil || library.Maven != nil || library.Cran != nil ||
		library.Requirements != "" || library.Egg != "" { //nolint:staticcheck // a deprecated type still sets the library type
		return nil
	}
	return failure("library type is required", "Set one of whl, jar, pypi, maven, cran or requirements")
}

// run_as is the identity jobs, pipelines, alerts and agents run as: each resource without its own
// gets the bundle's. With an identity other than the deploying user, only the resources whose API
// supports one may be deployed.

//spec:output Telemetry.UseLegacyRunAs
func useLegacyRunAsTelemetry(
	legacy bool, // experimental.use_legacy_run_as
) *bool {
	return new(legacy)
}

//spec:output Telemetry.RunAsSet
func runAsSetTelemetry(
	hasRunAs bool, // presence(run_as)
) *bool {
	return new(hasRunAs)
}

// runAsUnsupportedResources are the resource types (by plural name) whose API does not support a
// run_as identity other than the deploying user. Dashboards are checked one by one: only those
// with embed_credentials set are affected.
var runAsUnsupportedResources = []string{
	"model_serving_endpoints",
	"quality_monitors",
	"data_quality_monitors",
	"apps",
}

// The legacy mode of run_as does not support a group.
func checkRunAs(
	runAs jobs.JobRunAs, // run_as
	legacy bool, // experimental.use_legacy_run_as
	groupWritten bool, // written(run_as.group_name)
	userName string, // workspace.current_user.userName
	all config.Resources, // resources
) diag.Diagnostics {
	if legacy {
		if runAs.GroupName == "" && !groupWritten {
			return nil
		}
		return failure("run_as.group_name is not supported with experimental.use_legacy_run_as; disable experimental.use_legacy_run_as to use a group identity", "")
	}
	if !oneIdentity(&runAs) {
		return failure("run_as section must specify exactly one non-empty identity: user_name, service_principal_name, or group_name", "")
	}
	identity := cmp.Or(runAs.ServicePrincipalName, runAs.UserName)
	if runAs.GroupName == "" && identity == userName {
		return nil
	}
	if runAs.GroupName != "" {
		identity = fmt.Sprintf("group %q", runAs.GroupName)
		for _, alert := range all.Alerts {
			if alert.RunAs == nil {
				return failure("alerts do not support run_as.group_name; set run_as.user_name or run_as.service_principal_name on each alert", "")
			}
		}
	}
	unsupported := func(resourceType string, path *structpath.PathNode) diag.Diagnostic {
		return diag.Diagnostic{
			Severity: diag.Error,
			Summary: fmt.Sprintf("%s do not support a setting a run_as user that is different from the owner.\n"+
				"Current identity: %s. Run as identity: %s.\n"+
				"See https://docs.databricks.com/dev-tools/bundles/run-as.html to learn more about the run_as property.", resourceType, userName, identity),
			Paths: []*structpath.PathNode{path},
		}
	}
	// In the order of AllResources; dashboards keep their place in it.
	var diags diag.Diagnostics
	for _, group := range all.AllResources() {
		resourceType := group.Description.PluralName
		if resourceType == "dashboards" {
			for _, key := range slices.Sorted(maps.Keys(all.Dashboards)) {
				if all.Dashboards[key].EmbedCredentials {
					diags = append(diags, unsupported("dashboards with embed_credentials set to true", structpath.NewPath(nil, "resources", "dashboards", key)))
				}
			}
			continue
		}
		if len(group.Resources) > 0 && slices.Contains(runAsUnsupportedResources, resourceType) {
			diags = append(diags, unsupported(resourceType, structpath.NewPath(nil, "resources", resourceType)))
		}
	}
	return diags
}

// oneIdentity reports whether run_as names exactly one identity; the resources get only such a
// run_as, and checkRunAs reports any other.
func oneIdentity(runAs *jobs.JobRunAs) bool {
	count := 0
	for _, identity := range []string{runAs.UserName, runAs.ServicePrincipalName, runAs.GroupName} {
		if identity != "" {
			count++
		}
	}
	return count == 1
}

func checkLegacyRunAs(
	legacy bool, // experimental.use_legacy_run_as
	hasRunAs bool, // presence(run_as)
) diag.Diagnostics {
	if !legacy || !hasRunAs {
		return nil
	}
	return warning("You are using the legacy mode of run_as. The support for this mode is experimental and might be removed in a future release of the CLI. In order to run the pipelines in your DABs project as the run_as user this mode changes the owners of the pipelines to the run_as identity, which requires the user deploying the bundle to be a workspace admin, and also a Metastore admin if the pipeline target is in UC.", "")
}

func defaultJobRunAs(
	runAs *jobs.JobRunAs, // run_as
) (
	jobRunAs *jobs.JobRunAs, // resources.jobs.*.run_as
	present bool,
) {
	if runAs == nil || !oneIdentity(runAs) {
		return nil, false
	}
	return &jobs.JobRunAs{GroupName: runAs.GroupName, ServicePrincipalName: runAs.ServicePrincipalName, UserName: runAs.UserName}, true
}

// Legacy mode makes the run_as identity the owner of the pipelines instead.
func defaultPipelineRunAs(
	runAs *jobs.JobRunAs, // run_as
	legacy bool, // experimental.use_legacy_run_as
) (
	pipelineRunAs *pipelines.RunAs, // resources.pipelines.*.run_as
	present bool,
) {
	if runAs == nil || !oneIdentity(runAs) || legacy {
		return nil, false
	}
	return &pipelines.RunAs{GroupName: runAs.GroupName, ServicePrincipalName: runAs.ServicePrincipalName, UserName: runAs.UserName}, true
}

// An alert cannot run as a group: checkRunAs reports an alert without its own run_as then.
func defaultAlertRunAs(
	runAs *jobs.JobRunAs, // run_as
	legacy bool, // experimental.use_legacy_run_as
) (
	alertRunAs *sql.AlertV2RunAs, // resources.alerts.*.run_as
	present bool,
) {
	if runAs == nil || !oneIdentity(runAs) || legacy || runAs.GroupName != "" {
		return nil, false
	}
	return &sql.AlertV2RunAs{ServicePrincipalName: runAs.ServicePrincipalName, UserName: runAs.UserName}, true
}

// An agent cannot run as a group either: checkZeroOpsAgentRunAs reports one that has no run_as.
func defaultZeroOpsAgentRunAs(
	runAs *jobs.JobRunAs, // run_as
) (
	agentRunAs *zeroops.ExecutionIdentity, // resources.zero_ops_agents.*.run_as
	present bool,
) {
	if runAs == nil || !oneIdentity(runAs) || runAs.GroupName != "" {
		return nil, false
	}
	return &zeroops.ExecutionIdentity{UserName: runAs.UserName, ServicePrincipalName: runAs.ServicePrincipalName}, true
}

// An agent's own run_as has exactly one identity; one written whole as a reference, such as
// ${resources.zero_ops_agents.other.run_as}, is not checked here: its value is known at deploy. Without one, the agent needs the bundle's, which is not a group.
func checkZeroOpsAgentRunAs(
	agentRunAs *zeroops.ExecutionIdentity, // resources.zero_ops_agents.*.run_as
	hasAgentRunAs bool,
	reference string,
	runAs *jobs.JobRunAs, // run_as
) diag.Diagnostics {
	switch {
	case reference != "":
		return nil
	case hasAgentRunAs && (agentRunAs.UserName == "") == (agentRunAs.ServicePrincipalName == ""):
		return failure("run_as must specify exactly one non-empty identity: user_name or service_principal_name", "")
	case hasAgentRunAs:
		return nil
	case runAs == nil:
		return failure("run_as is required for ZeroOps agents", "Set run_as on the agent, the bundle, or the selected target.")
	}
	return failure("zero_ops_agents do not support run_as.group_name; set run_as.user_name or run_as.service_principal_name on each agent", "")
}

// Legacy mode makes the run_as identity the owner of each pipeline: the IS_OWNER entry replaces
// the identity's own entries. The deploying user is the owner already, and gets no entry: see
// https://github.com/databricks/terraform-provider-databricks/issues/2407.
func legacyPipelineOwners(
	permissions []resources.PipelinePermission, // resources.pipelines.*.permissions
	legacy bool, // experimental.use_legacy_run_as
	runAs *jobs.JobRunAs, // run_as
	userName string, // workspace.current_user.userName
) (
	owned []resources.PipelinePermission, // resources.pipelines.*.permissions
	sources [][]int,
) {
	if !legacy || runAs == nil || runAs.UserName == userName || runAs.ServicePrincipalName == userName {
		return permissions, nil
	}
	for i, p := range permissions {
		if runAs.ServicePrincipalName != "" && p.ServicePrincipalName == runAs.ServicePrincipalName ||
			runAs.UserName != "" && p.UserName == runAs.UserName {
			continue
		}
		owned = append(owned, p)
		sources = append(sources, []int{i})
	}
	owned = append(owned, resources.PipelinePermission{
		Level:                pipelines.PipelinePermissionLevelIsOwner,
		ServicePrincipalName: runAs.ServicePrincipalName,
		UserName:             runAs.UserName,
	})
	return owned, append(sources, nil)
}

// A policy document may be written as inline YAML: it is sent as JSON.
func rewritePolicyDocument(
	document any, // resources.cluster_policies.*.{definition, policy_family_definition_overrides}
	key string,
	path *structpath.PathNode,
) (
	inlined any, // resources.cluster_policies.*.{definition, policy_family_definition_overrides}
	diags diag.Diagnostics,
) {
	s, ok, kind, err := InlineJSON(document)
	switch {
	case err != nil:
		return document, diag.Errorf("failed to marshal inline %s: %v", key, err)
	case kind != "":
		d := failure(fmt.Sprintf("%s must be a string or map, got %s", key, kind), "")
		d[0].Paths = []*structpath.PathNode{path}
		return document, d
	case ok:
		return s, nil
	}
	return document, nil
}

// A lifecycle.depends_on entry names another resource of the bundle. The errors are in the order
// of their paths.
func checkLifecycleDependsOn(
	all config.Resources, // resources
) diag.Diagnostics {
	var diags diag.Diagnostics
	for _, group := range all.AllResources() {
		for key, resource := range group.Resources {
			if reflect.ValueOf(resource).IsNil() {
				continue
			}
			self := "resources." + group.Description.PluralName + "." + key
			for i, dep := range resource.GetLifecycle().GetDependsOn() {
				target, err := all.ResolveDependsOn(dep.Resource)
				if err == nil && target == self {
					err = fmt.Errorf("resource %q cannot depend on itself", dep.Resource)
				}
				if err != nil {
					d := failure("invalid lifecycle.depends_on: "+err.Error(), "")
					d[0].Paths = []*structpath.PathNode{structpath.NewPath(nil, "resources", group.Description.PluralName, key, "lifecycle", "depends_on", i, "resource")}
					diags = diags.Extend(d)
				}
			}
		}
	}
	slices.SortStableFunc(diags, func(a, b diag.Diagnostic) int {
		return cmp.Compare(a.Paths[0].String(), b.Paths[0].String())
	})
	return diags
}

// The python wheel wrapper installs local libraries on any compute, but it is not available in
// source-linked deployment mode.
func checkWheelWrapperSourceLinked(
	pythonWheelWrapperOn bool,
	sourceLinkedMode bool,
) diag.Diagnostics {
	if pythonWheelWrapperOn && sourceLinkedMode {
		return warning("Python wheel notebook wrapper is not available when using source-linked deployment mode. You can disable this mode by setting 'workspace.sync_mode: overwrite'", "")
	}
	return nil
}

// The python wheel wrapper is on when the user enables it.
func pythonWheelWrapperOn(
	wrapper *bool, // experimental.python_wheel_wrapper
) bool {
	return config.IsExplicitlyEnabled(wrapper)
}

// The deployment is source-linked when its sync mode, as the bundle computes it, is in place.
func sourceLinkedMode(
	syncMode config.SyncMode, // workspace.sync_mode
	immutableFolder *bool, // experimental.immutable_folder
	sourceLinked *bool, // presets.source_linked_deployment
) bool {
	return config.EffectiveSyncMode(syncMode, immutableFolder, sourceLinked) == config.SyncModeInPlace
}

// The Spark version of each existing cluster that a task with local libraries runs on, by its ID. A
// cluster that cannot be read is logged and left out, and its task is not checked. A reference to a
// cluster of the bundle is read from its definition instead.
//
//spec:effect sync
func clusterSparkVersions(
	ctx context.Context,
	b *bundle.Bundle,
	jobsByKey map[string]*resources.Job, // resources.jobs
) (map[string]string, error) {
	ids := map[string]bool{}
	for _, tasks := range libraries.TasksWithLocalLibrariesByJob(jobsByKey) {
		for _, task := range tasks {
			if id := task.ExistingClusterId; id != "" && !strings.HasPrefix(id, "${") {
				ids[id] = true
			}
		}
	}
	versions := map[string]string{}
	if len(ids) == 0 {
		return versions, nil
	}
	workspaceClient, err := b.WorkspaceClientE(ctx)
	if err != nil {
		return nil, err
	}
	for _, id := range slices.Sorted(maps.Keys(ids)) {
		details, err := workspaceClient.Clusters.GetByClusterId(ctx, id)
		if err != nil {
			log.Warnf(ctx, "unable to get spark version for cluster %s, err: %s", id, err.Error())
			continue
		}
		versions[id] = details.SparkVersion
	}
	return versions, nil
}

// A Python wheel task with local libraries needs compute of DBR 13.1 or later, unless the wrapper is
// on. The Spark versions of existing clusters are read only when a task needs one.
func checkPythonWheelDBR(
	ctx context.Context,
	jobsByKey map[string]*resources.Job, // resources.jobs
	clusters map[string]*resources.Cluster, // resources.clusters
	pythonWheelWrapperOn bool,
	clusterSparkVersions func() (map[string]string, error),
) diag.Diagnostics {
	if pythonWheelWrapperOn {
		return nil
	}
	var diags diag.Diagnostics
	var versions map[string]string
	tasksByJob := libraries.TasksWithLocalLibrariesByJob(jobsByKey)
	for _, jobKey := range slices.Sorted(maps.Keys(tasksByJob)) {
		job := jobsByKey[jobKey]
		for _, task := range tasksByJob[jobKey] {
			if task.NewCluster != nil && lowerThanExpectedVersion(task.NewCluster.SparkVersion) {
				diags = diags.Extend(failure(fmt.Sprintf("task %s uses cluster with incompatible DBR version %s", task.TaskKey, task.NewCluster.SparkVersion), ""))
				continue
			}

			if task.JobClusterKey != "" {
				// The key names a job cluster of the task's own job; other jobs may reuse it.
				for _, cluster := range job.JobClusters {
					if task.JobClusterKey == cluster.JobClusterKey && cluster.NewCluster != nil && cluster.NewCluster.SparkVersion != "" && lowerThanExpectedVersion(cluster.NewCluster.SparkVersion) {
						diags = diags.Extend(failure(fmt.Sprintf("job cluster %s uses incompatible DBR version %s", cluster.JobClusterKey, cluster.NewCluster.SparkVersion), ""))
						continue
					}
				}
			}

			if task.ExistingClusterId != "" {
				var version string
				if strings.HasPrefix(task.ExistingClusterId, "${") {
					p, ok := structpath.PureReferenceToPath(task.ExistingClusterId)
					if !ok || p.Len() < 3 {
						log.Warnf(ctx, "unable to parse cluster key from %s", task.ExistingClusterId)
						continue
					}
					if p.KeyAt(0) != "resources" || p.KeyAt(1) != "clusters" {
						log.Warnf(ctx, "incorrect variable reference for cluster id %s", task.ExistingClusterId)
						continue
					}
					cluster, ok := clusters[p.KeyAt(2)]
					if !ok {
						log.Warnf(ctx, "unable to find cluster with key %s", p.KeyAt(2))
						continue
					}
					version = cluster.SparkVersion
				} else {
					if versions == nil {
						var err error
						if versions, err = clusterSparkVersions(); err != nil {
							return diags.Extend(diag.FromErr(err))
						}
					}
					v, ok := versions[task.ExistingClusterId]
					if !ok {
						continue
					}
					version = v
				}
				if lowerThanExpectedVersion(version) {
					diags = diags.Extend(failure(fmt.Sprintf("task %s uses cluster with incompatible DBR version %s", task.TaskKey, version), ""))
					continue
				}
			}
		}
	}
	if len(diags) > 0 {
		diags = diags.Extend(failure("Python wheel tasks require compute with DBR 13.3+ to include local libraries. Please change your cluster configuration or use the experimental 'python_wheel_wrapper' setting. See https://docs.databricks.com/dev-tools/bundles/python-wheel.html for more information.", ""))
	}
	return diags
}

// lowerThanExpectedVersion reports whether a DBR version is older than 13.1. A version that is not
// a number, such as "latest-stable", is taken as compatible: its minor version is unknown.
func lowerThanExpectedVersion(sparkVersion string) bool {
	parts := strings.Split(sparkVersion, ".")
	if len(parts) < 2 {
		return false
	}

	if len(parts[1]) > 0 && parts[1][0] == 'x' { // treat versions like 13.x as the very latest minor (13.99)
		parts[1] = "99"
	}

	// if any of the version parts are not numbers, we can't compare
	// so consider it as compatible version
	if _, err := strconv.Atoi(parts[0]); err != nil {
		return false
	}

	if _, err := strconv.Atoi(parts[1]); err != nil {
		return false
	}

	v := "v" + parts[0] + "." + parts[1]
	return semver.Compare(v, "v13.1") < 0
}

// Unity Catalog names are unique, so the second resource that defines a name fails to create. A
// catalog or schema named by a reference to a bundle resource has the name that resource defines.
func checkDuplicateUCNames(
	catalogs map[string]*resources.Catalog, // resources.catalogs
	schemas map[string]*resources.Schema, // resources.schemas
	volumes map[string]*resources.Volume, // resources.volumes
) diag.Diagnostics {
	// ucName is a resource type and its UC name; unused parts stay empty.
	type ucName struct{ kind, catalog, schema, name string }
	groups := map[ucName][]string{}
	for k, c := range catalogs {
		if c != nil && c.Name != "" {
			n := ucName{kind: "catalogs", name: c.Name}
			groups[n] = append(groups[n], k)
		}
	}
	for k, s := range schemas {
		if s != nil && s.CatalogName != "" && s.Name != "" {
			n := ucName{kind: "schemas", catalog: ucNameOf(catalogs, schemas, s.CatalogName), name: s.Name}
			groups[n] = append(groups[n], k)
		}
	}
	for k, v := range volumes {
		if v != nil && v.CatalogName != "" && v.SchemaName != "" && v.Name != "" {
			n := ucName{kind: "volumes", catalog: ucNameOf(catalogs, schemas, v.CatalogName), schema: ucNameOf(catalogs, schemas, v.SchemaName), name: v.Name}
			groups[n] = append(groups[n], k)
		}
	}

	var diags diag.Diagnostics
	for n, keys := range groups {
		if len(keys) < 2 {
			continue
		}
		slices.Sort(keys)
		var fullName string
		switch n.kind {
		case "catalogs":
			fullName = "catalog " + n.name
		case "schemas":
			fullName = "schema " + n.catalog + "." + n.name
		default:
			fullName = "volume " + n.catalog + "." + n.schema + "." + n.name
		}
		var paths []*structpath.PathNode
		var names []string
		for _, k := range keys {
			p := structpath.NewPath(nil, "resources", n.kind, k)
			paths = append(paths, p)
			names = append(names, p.String())
		}
		d := warning(fmt.Sprintf("%s is defined by several resources: %s", fullName, strings.Join(names, ", ")), "Unity Catalog names are unique, so deploy fails when it creates the second one.")
		d[0].Paths = paths
		diags = diags.Extend(d)
	}
	slices.SortFunc(diags, func(x, y diag.Diagnostic) int { return strings.Compare(x.Summary, y.Summary) })
	return diags
}

// ucNameOf is the name that a ${resources.catalogs.<key>.name} or ${resources.schemas.<key>.name}
// reference stands for, and any other value unchanged: the references are those that the capture of
// UC dependencies wrote.
func ucNameOf(
	catalogs map[string]*resources.Catalog,
	schemas map[string]*resources.Schema,
	value string,
) string {
	rest, ok := strings.CutPrefix(value, "${resources.")
	if !ok {
		return value
	}
	rest, ok = strings.CutSuffix(rest, ".name}")
	if !ok {
		return value
	}
	kind, key, ok := strings.Cut(rest, ".")
	if !ok {
		return value
	}
	switch kind {
	case "catalogs":
		if c := catalogs[key]; c != nil {
			return c.Name
		}
	case "schemas":
		if s := schemas[key]; s != nil {
			return s.Name
		}
	}
	return value
}

// The parent folder of a dashboard or a genie space is in the workspace file system. An unset one
// is left to the default, below workspace.resource_path, which has the prefix already; a written
// empty one is the workspace root. It is normalized again for resources that Python changes.
func setParentPath(
	parentPath string, // resources.{dashboards.*.parent_path, genie_spaces.*.parent_path}
	written bool, // written
) (
	prefixed string, // resources.{dashboards.*.parent_path, genie_spaces.*.parent_path}
	present bool,
) {
	switch {
	case parentPath == "" && !written:
		return "", false
	case parentPath == "/Workspace" || strings.HasPrefix(parentPath, "/Workspace/"):
		return parentPath, true
	}
	return path.Join("/Workspace", parentPath), true
}

// A local library path that is a glob is replaced by one library per match, in the order of the
// matches; a path with no match is kept. The glob is read from the bundle root, as the process
// working directory can be any directory within the bundle.
func rewritePipelineLibraryGlobs(
	ctx context.Context,
	bundleRootPath string, // b.BundleRootPath
	path *structpath.PathNode,
	libraries []pipelines.PipelineLibrary, // resources.pipelines.*.libraries
) (
	expanded []pipelines.PipelineLibrary, // resources.pipelines.*.libraries
	sources [][]int,
	diags diag.Diagnostics,
) {
	for i, lib := range libraries {
		libs, libDiags, err := expandPipelineLibraryGlob(ctx, bundleRootPath, structpath.NewIndex(path, i), lib)
		diags = diags.Extend(libDiags)
		if err != nil {
			return nil, nil, diags.Extend(diag.FromErr(err))
		}
		for _, l := range libs {
			expanded = append(expanded, l)
			sources = append(sources, []int{i})
		}
	}
	return expanded, sources, diags
}

// expandPipelineLibraryGlob returns the libraries that replace lib: one per match of its glob path.
// libPath is the path of lib in the configuration; it is used for the "**" warning.
func expandPipelineLibraryGlob(ctx context.Context, bundleRootPath string, libPath *structpath.PathNode, lib pipelines.PipelineLibrary) ([]pipelines.PipelineLibrary, diag.Diagnostics, error) {
	// Probe for the path field in the library.
	var field, path string
	var withPath func(path string) pipelines.PipelineLibrary
	switch {
	case lib.Notebook != nil && lib.Notebook.Path != "":
		field, path = "notebook", lib.Notebook.Path
		withPath = func(path string) pipelines.PipelineLibrary {
			nl, notebook := lib, *lib.Notebook
			notebook.Path = path
			nl.Notebook = &notebook
			return nl
		}
	case lib.File != nil && lib.File.Path != "":
		field, path = "file", lib.File.Path
		withPath = func(path string) pipelines.PipelineLibrary {
			nl, file := lib, *lib.File
			file.Path = path
			nl.File = &file
			return nl
		}
	default:
		// Neither of the library paths were found (or the path is empty). This is likely
		// an invalid node, but it isn't this rule's job to enforce that. Return the original value.
		return []pipelines.PipelineLibrary{lib}, nil, nil
	}

	// If the path is not a local path, return the original value.
	if !libraries.IsLocalPath(path) {
		return []pipelines.PipelineLibrary{lib}, nil, nil
	}

	var diags diag.Diagnostics
	if strings.Contains(path, "**") {
		diags = diag.Diagnostics{{
			Severity: diag.Warning,
			Summary:  "** in a library path matches exactly one directory level, like *; files at other depths are not included",
			Detail:   "To include the files under a directory at any depth, use a glob library whose include is the directory followed by /**.",
			Paths:    []*structpath.PathNode{structpath.NewPath(libPath, field, "path")},
		}}
	}

	matches, err := filepath.Glob(filepath.Join(bundleRootPath, path))
	if err != nil {
		return nil, diags, err
	}

	// If there are no matches, return the original value.
	if len(matches) == 0 {
		return []pipelines.PipelineLibrary{lib}, diags, nil
	}

	matches = patchwheel.FilterLatestWheels(ctx, matches)

	// Emit a new value for each match.
	var expanded []pipelines.PipelineLibrary
	for _, match := range matches {
		m, err := filepath.Rel(bundleRootPath, match)
		if err != nil {
			return nil, diags, err
		}
		expanded = append(expanded, withPath(filepath.ToSlash(m)))
	}

	return expanded, diags, nil
}

// A privilege that a grant lists more than once is kept where it first appears.
func rewriteGrantPrivileges(
	privileges []catalog.Privilege, // resources.{catalogs,schemas,external_locations,secrets,volumes,registered_models,vector_search_indexes}.*.grants[*].privileges
) (
	unique []catalog.Privilege, // resources.{catalogs,schemas,external_locations,secrets,volumes,registered_models,vector_search_indexes}.*.grants[*].privileges
	sources [][]int,
) {
	seen := make(map[catalog.Privilege]bool, len(privileges))
	unique = make([]catalog.Privilege, 0, len(privileges))
	sources = make([][]int, 0, len(privileges))
	for i, p := range privileges {
		if seen[p] {
			continue
		}
		seen[p] = true
		unique = append(unique, p)
		sources = append(sources, []int{i})
	}
	if len(unique) == len(privileges) {
		return privileges, nil
	}
	return unique, sources
}

// Two materialized features of a set may not declare the same member: the identity the service
// shares (resources.MaterializedFeatureMemberKey). The error names every feature that declares a
// shared member, once and sorted, and places itself at each of the members.
func checkMaterializedFeatureMembers(
	members []ml.MaterializedFeature, // resources.materialization_sets.*.materialized_features
	key string,
) diag.Diagnostics {
	indicesByKey := map[string][]int{}
	for i, member := range members {
		_, memberKey := resources.MaterializedFeatureMemberKey(member)
		indicesByKey[memberKey] = append(indicesByKey[memberKey], i)
	}

	featureNames := map[string]bool{}
	var indices []int
	for _, group := range indicesByKey {
		if len(group) < 2 {
			continue
		}
		for _, i := range group {
			featureNames[members[i].FeatureName] = true
			indices = append(indices, i)
		}
	}
	if len(featureNames) == 0 {
		return nil
	}

	slices.Sort(indices)
	setPath := structpath.NewPath(nil, "resources", "materialization_sets", key)
	paths := make([]*structpath.PathNode, 0, len(indices))
	for _, i := range indices {
		paths = append(paths, structpath.NewPath(setPath, "materialized_features", i))
	}

	names := slices.Sorted(maps.Keys(featureNames))
	quoted := make([]string, len(names))
	for i, name := range names {
		quoted[i] = "'" + name + "'"
	}
	return diag.Diagnostics{{
		Severity: diag.Error,
		Summary: fmt.Sprintf(
			"Features %s in materialization set '%s' each declares more than one materialized "+
				"feature with the following same fields: %s, which is not allowed.",
			strings.Join(quoted, ", "), key, resources.MaterializedFeatureMemberKeyFieldDescription),
		Paths: paths,
	}}
}

// A secret's value is a variable reference, so that no plain value is stored in the configuration
// file, and the variable has no default, which would be stored there too. The value is read as
// written: a reference is one only before the variables are resolved. Secrets that Python defines
// are not checked, as they were not when this ran first.

// checkSecretEntry reports a secret entry that is null: it has no value, which is not a string.
//
//spec:locations exact
func checkSecretEntry(
	present bool, // presence(resources.secrets.*)
	key string,
	path *structpath.PathNode,
) diag.Diagnostics {
	if present {
		return nil
	}
	d := failure("Secret value must be a string", fmt.Sprintf(`The secret value for "%s" must be a string.`, key))
	d[0].Paths = []*structpath.PathNode{structpath.NewStringKey(path, "value")}
	return d
}

// checkSecretValue reports a secret value that is not a variable reference, or a reference to a
// variable with a default.
//
//spec:locations exact
func checkSecretValue(
	value string, // resources.secrets.*.value@raw
	_ bool, // presence
	written bool, // written
	key string,
	path *structpath.PathNode,
	variables map[string]*variable.Variable, // variables
	cfg config.Root, // b.Config
) diag.Diagnostics {
	// An explicit empty value is forced, so it is not a reference either.
	if value == "" && !written {
		return failure("Secret value must be a string", fmt.Sprintf(`The secret value for "%s" must be a string.`, key))
	}
	if !structvar.IsPureVariableReference(value) {
		return failure("Secret value must be a variable reference", fmt.Sprintf(`The secret value for "%s" must be a variable reference (e.g., ${var.my_secret}).
Plain text secret values are not allowed to prevent leaking secrets in configuration files.
Use bundle variables to pass secret values at deployment time.`, key))
	}

	refPath, ok := structpath.PureReferenceToPath(value)
	if !ok {
		return nil
	}
	varName, ok := referencedVariableName(refPath)
	if !ok {
		return nil
	}
	v, exists := variables[varName]
	if !exists || v == nil || !v.HasDefault() {
		return nil
	}

	// The default path in the dynamic config for the variable's default field.
	defaultPath := structpath.NewPath(nil, "variables", varName, "default")
	locations := append(cfg.GetLocationsOfExact(defaultPath), cfg.GetLocationsOfExact(path)...)

	detail := fmt.Sprintf(`The variable "%s" used for the secret "%s" must not have a default value.
A default value is stored in plain text in the configuration file, which defeats the purpose of using a variable reference for a secret.
Remove the default value and pass the secret value at deployment time using "--var", the BUNDLE_VAR_%s environment variable, or a variable overrides file.`, varName, key, varName)
	// A value passed that way never reaches ${variables.<name>.default}.
	if refPath.KeyAt(0) == "variables" && refPath.KeyAt(2) == "default" {
		valueRef := structpath.Join(structpath.NewPath(nil, "var", varName), refPath.SkipPrefix(3).AsSlice()...)
		detail += fmt.Sprintf("\nReference the value as ${%s}: ${%s} reads only the default.", valueRef, refPath)
	}

	d := failure("Variable used for secret value must not have a default value", detail)
	d[0].Locations = locations
	d[0].Paths = []*structpath.PathNode{path}
	return d
}

// referencedVariableName returns the variable that refPath reads: ${var.<name>} or
// ${variables.<name>.value} (its value), or ${variables.<name>.default} (its default), each
// optionally followed by a field of a complex variable.
func referencedVariableName(refPath *structpath.PathNode) (string, bool) {
	switch {
	case refPath.Len() >= 2 && refPath.KeyAt(0) == "var":
		return refPath.KeyAt(1), true
	case refPath.Len() >= 3 && refPath.KeyAt(0) == "variables" && (refPath.KeyAt(2) == "value" || refPath.KeyAt(2) == "default"):
		return refPath.KeyAt(1), true
	}
	return "", false
}

// The serialized dashboard is the content of file_path when the bundle does not set it, and the
// inline value otherwise. The content is read here, as the workspace cannot read a dashboard file
// through the file system.
func setSerializedDashboard(
	serialized any, // resources.dashboards.*.serialized_dashboard
	present bool, // presence
	filePath string, // resources.dashboards.*.file_path
	loaded *map[string]string, // updates b.ResourceFilesLoaded
	path *structpath.PathNode,
	readDashboardFile func() (string, error),
) (
	value any, // resources.dashboards.*.serialized_dashboard
	diags diag.Diagnostics,
) {
	return loadSerialized(serialized, present, filePath, loaded, path, "serialized_dashboard", readDashboardFile)
}

// The serialized space is the content of file_path when the bundle does not set it, and the inline
// value otherwise.
func setSerializedSpace(
	serialized any, // resources.genie_spaces.*.serialized_space
	present bool, // presence
	filePath string, // resources.genie_spaces.*.file_path
	loaded *map[string]string, // updates b.ResourceFilesLoaded
	path *structpath.PathNode,
	readGenieSpaceFile func() (string, error),
) (
	value any, // resources.genie_spaces.*.serialized_space
	diags diag.Diagnostics,
) {
	return loadSerialized(serialized, present, filePath, loaded, path, "serialized_space", readGenieSpaceFile)
}

func readDashboardFile(
	root vfs.Path, // b.SyncRoot
	filePath string, // resources.dashboards.*.file_path
) (string, error) {
	contents, err := root.ReadFile(filePath)
	if err != nil {
		return "", fmt.Errorf("failed to read serialized dashboard from file_path %s: %w", filePath, err)
	}
	return string(contents), nil
}

func readGenieSpaceFile(
	root vfs.Path, // b.SyncRoot
	filePath string, // resources.genie_spaces.*.file_path
) (string, error) {
	contents, err := root.ReadFile(filePath)
	if err != nil {
		return "", fmt.Errorf("failed to read serialized genie space from file_path %s: %w", filePath, err)
	}
	return string(contents), nil
}

// loadSerialized is the value of a serialized field of a resource with a file_path. An unset field
// takes the content of the file, and the file is recorded for the resource. A set field is valid
// only when an earlier pass loaded it from the same file_path: Python may have edited it, so it is
// normalized as inline. The user setting it as well as file_path is an error.
func loadSerialized(
	value any,
	present bool,
	filePath string,
	loaded *map[string]string,
	path *structpath.PathNode,
	field string,
	readFile func() (string, error),
) (any, diag.Diagnostics) {
	if filePath == "" {
		return inlineSerialized(value, path, field)
	}
	resource := path.Parent().String()
	if !present {
		contents, err := readFile()
		if err != nil {
			return nil, diag.FromErr(err)
		}
		if *loaded == nil {
			*loaded = map[string]string{}
		}
		(*loaded)[resource] = filePath
		return contents, nil
	}
	// The content may be the old file's or Python's own, so it is neither kept nor replaced without
	// the user saying which.
	from, wasLoaded := (*loaded)[resource]
	switch {
	case !wasLoaded:
		return value, diag.Diagnostics{{
			Severity: diag.Error,
			Summary:  fmt.Sprintf("both file_path and %s are set; specify only one", field),
			Paths:    []*structpath.PathNode{path},
		}}
	case from != filePath:
		return value, diag.Diagnostics{{
			Severity: diag.Error,
			Summary:  mutator.FilePathChangedSummary(from, filePath, field),
			Paths:    []*structpath.PathNode{structpath.NewStringKey(path.Parent(), "file_path")},
		}}
	}
	return inlineSerialized(value, path, field)
}

// inlineSerialized marshals an inline map of a serialized field to a JSON string. The string is kept
// as it is, and a sequence is rejected: a top-level sequence is valid JSON, but not a dashboard or a
// space.
func inlineSerialized(value any, path *structpath.PathNode, field string) (any, diag.Diagnostics) {
	s, ok, kind, err := InlineJSON(value)
	if err != nil {
		return value, diag.FromErr(fmt.Errorf("failed to marshal inline %s: %w", field, err))
	}
	if kind != "" {
		return value, diag.Diagnostics{{
			Severity: diag.Error,
			Summary:  fmt.Sprintf("%s must be a string or map, got %s", field, kind),
			Paths:    []*structpath.PathNode{path},
		}}
	}
	if ok {
		return s, nil
	}
	return value, nil
}

// The defaults of resources: the value a resource takes where its configuration does not set it.
// A default runs once the resource is added, after the presets. A field the configuration writes,
// even as a zero, keeps what it writes; a default that returns present sets its zero as written.

// A parent folder that is not set is the resource path, which has the prefix of the bundle already.
func defaultParentPath(
	resourcePath string, // workspace.resource_path
	written bool, // written
) (
	parentPath string, // resources.{dashboards.*.parent_path, genie_spaces.*.parent_path, genie_agents.*.parent_path, alerts.*.parent_path}
	present bool,
) {
	if written {
		return "", false
	}
	return resourcePath, true
}

// Dashboards do not embed their credentials, as written out.
func defaultDashboardEmbedCredentials() (
	embedCredentials bool, // resources.dashboards.*.embed_credentials
	present bool,
) {
	return false, true
}

func defaultVolumeType(
	written bool, // written
) (
	volumeType catalog.VolumeType, // resources.volumes.*.volume_type
	present bool,
) {
	if written {
		return "", true
	}
	return catalog.VolumeTypeManaged, true
}

// Jobs queue their runs, as the API does since 2.2.
func defaultJobQueue(
	written bool, // written
) (
	queue *jobs.QueueSettings, // resources.jobs.*.queue
	present bool,
) {
	if written {
		return nil, false
	}
	return &jobs.QueueSettings{Enabled: true}, true
}

// Notebooks and jobs are clients of a workload type by default, as Terraform sets them, when the
// configuration writes the clients of the workload type and not the client itself.
func workloadClient(written, writtenClients bool) (bool, bool) {
	if written {
		return false, true
	}
	return true, writtenClients
}

func defaultJobClusterNotebooks(
	written bool, // written
	writtenClients bool, // written(resources.jobs.*.job_clusters[*].new_cluster.workload_type.clients)
) (
	notebooks bool, // resources.jobs.*.job_clusters[*].new_cluster.workload_type.clients.notebooks
	present bool,
) {
	return workloadClient(written, writtenClients)
}

func defaultJobClusterJobs(
	written bool, // written
	writtenClients bool, // written(resources.jobs.*.job_clusters[*].new_cluster.workload_type.clients)
) (
	clientJobs bool, // resources.jobs.*.job_clusters[*].new_cluster.workload_type.clients.jobs
	present bool,
) {
	return workloadClient(written, writtenClients)
}

func defaultClusterNotebooks(
	written bool, // written
	writtenClients bool, // written(resources.clusters.*.workload_type.clients)
) (
	notebooks bool, // resources.clusters.*.workload_type.clients.notebooks
	present bool,
) {
	return workloadClient(written, writtenClients)
}

func defaultClusterJobs(
	written bool, // written
	writtenClients bool, // written(resources.clusters.*.workload_type.clients)
) (
	clientJobs bool, // resources.clusters.*.workload_type.clients.jobs
	present bool,
) {
	return workloadClient(written, writtenClients)
}

// Pipelines are ADVANCED in the CURRENT channel, as Terraform sets them.
func defaultPipelineEdition(
	written bool, // written
) (
	edition string, // resources.pipelines.*.edition
	present bool,
) {
	if written {
		return "", true
	}
	return "ADVANCED", true
}

func defaultPipelineChannel(
	written bool, // written
) (
	channel string, // resources.pipelines.*.channel
	present bool,
) {
	if written {
		return "", true
	}
	return "CURRENT", true
}

// SQL warehouses are sized and stopped as Terraform sizes them.
func defaultAutoStopMins(
	written bool, // written
) (
	autoStopMins int, // resources.sql_warehouses.*.auto_stop_mins
	present bool,
) {
	if written {
		return 0, true
	}
	return 120, true
}

func defaultEnablePhoton(
	written bool, // written
) (
	enablePhoton bool, // resources.sql_warehouses.*.enable_photon
	present bool,
) {
	if written {
		return false, true
	}
	return true, true
}

func defaultMaxNumClusters(
	written bool, // written
) (
	maxNumClusters int, // resources.sql_warehouses.*.max_num_clusters
	present bool,
) {
	if written {
		return 0, true
	}
	return 1, true
}

func defaultSpotInstancePolicy(
	written bool, // written
) (
	spotInstancePolicy sql.SpotInstancePolicy, // resources.sql_warehouses.*.spot_instance_policy
	present bool,
) {
	if written {
		return "", true
	}
	return sql.SpotInstancePolicyCostOptimized, true
}

// An app has no description unless the configuration writes one, as an empty one.
func defaultAppDescription() (
	description string, // resources.apps.*.description
	present bool,
) {
	return "", true
}

// Clusters terminate after an hour of inactivity, as Terraform does.
func defaultAutoterminationMinutes(
	written bool, // written
) (
	autoterminationMinutes int, // resources.clusters.*.autotermination_minutes
	present bool,
) {
	if written {
		return 0, true
	}
	return 60, true
}
