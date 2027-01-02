package rules

import (
	"cmp"
	"context"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/mutator"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/iamutil"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/tags"
	"github.com/databricks/cli/libs/textutil"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/databricks/databricks-sdk-go/service/dataquality"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/databricks/databricks-sdk-go/service/ml"
	"github.com/databricks/databricks-sdk-go/service/sql"
	"github.com/databricks/databricks-sdk-go/service/zeroops"
)

// The presets: the defaults of a development target, and what the presets do to resources.

// The rules of this file are the defaults of development mode. They do nothing in other modes,
// and run before the resources are initialized: presets of resources are read from them.
const developmentConcurrentRuns = 4

// Development mode disables the deployment lock unless the configuration enables it.
func setDevelopmentLock(
	ctx context.Context,
	enabled bool, // bundle.deployment.lock.enabled
	hasEnabled bool,
	mode config.Mode, // bundle.mode
) (
	lockEnabled bool, // bundle.deployment.lock.enabled
	present bool,
) {
	if mode != config.Development || enabled {
		return enabled, hasEnabled
	}
	log.Infof(ctx, "Development mode: disabling deployment lock since bundle.deployment.lock.enabled is not set to true")
	return false, true
}

// The name prefix carries the short name of the current user, so that developers do not collide.
func defaultNamePrefix(
	mode config.Mode, // bundle.mode
	user *config.User, // workspace.current_user
) (
	namePrefix string, // presets.name_prefix
) {
	if mode != config.Development {
		return ""
	}
	return "[dev " + user.ShortName + "] "
}

// The dev tag is normalized like the tags of the resources it is added to, so it is set even when
// the configuration sets no tags at all.
func setDevelopmentTags(
	tags map[string]string, // presets.tags
	mode config.Mode, // bundle.mode
	user *config.User, // workspace.current_user
	tagging tags.Cloud, // b.Tagging
) (
	developmentTags map[string]string, // presets.tags
) {
	if mode != config.Development {
		return tags
	}
	if tags == nil {
		tags = map[string]string{}
	}
	if _, ok := tags["dev"]; !ok {
		tags["dev"] = tagging.NormalizeValue(user.ShortName)
	}
	return tags
}

func defaultJobsMaxConcurrentRuns(
	mode config.Mode, // bundle.mode
) (
	jobsMaxConcurrentRuns int, // presets.jobs_max_concurrent_runs
) {
	if mode != config.Development {
		return 0
	}
	return developmentConcurrentRuns
}

func defaultTriggerPauseStatus(
	mode config.Mode, // bundle.mode
) (
	triggerPauseStatus string, // presets.trigger_pause_status
) {
	if mode != config.Development {
		return ""
	}
	return config.Paused
}

// Development mode develops pipelines unless the target turns it off.
func setPipelinesDevelopmentPreset(
	development bool, // presets.pipelines_development
	hasDevelopment bool,
	mode config.Mode, // bundle.mode
) (
	pipelinesDevelopment bool, // presets.pipelines_development
	present bool,
) {
	if mode != config.Development || hasDevelopment && !development {
		return development, hasDevelopment
	}
	return true, true
}

// The presets apply to a resource once, when it is added: from YAML before the Python code runs,
// and to the resources the Python code adds.

// presetTag is one tag of the presets.
type presetTag struct{ key, value string }

// presetTags lists the tags of the presets in the order of their keys, so that the tags added to
// a resource are in a stable order.
func presetTags(
	tagsByKey map[string]string, // presets.tags
) []presetTag {
	var out []presetTag
	for k, v := range tagsByKey {
		out = append(out, presetTag{key: k, value: v})
	}
	slices.SortFunc(out, func(a, b presetTag) int { return cmp.Compare(a.key, b.key) })
	return out
}

// Set before the checks: the telemetry records the prefix even when the configuration is invalid.
//
//spec:output Telemetry.PresetsNamePrefixIsSet
func presetsNamePrefixIsSet(
	prefix string, // presets.name_prefix
) *bool {
	return new(prefix != "")
}

func checkTriggerPauseStatus(
	status string, // presets.trigger_pause_status
) diag.Diagnostics {
	if status == "" || status == config.Paused || status == config.Unpaused {
		return nil
	}
	return failure("Invalid value for trigger_pause_status, should be PAUSED or UNPAUSED", "")
}

// The prefix goes in front of every name, including an empty one, as the presets always did.
func setPrefixedName(
	name string, // resources.{pipelines.*.name, cluster_policies.*.name, sql_warehouses.*.name, models.*.name, clusters.*.cluster_name, instance_pools.*.instance_pool_name, alerts.*.display_name, genie_agents.*.display_name, zero_ops_agents.*.display_name, dashboards.*.display_name, genie_spaces.*.title}
	prefix string, // presets.name_prefix
) (
	prefixedName string, // resources.{pipelines.*.name, cluster_policies.*.name, sql_warehouses.*.name, models.*.name, clusters.*.cluster_name, instance_pools.*.instance_pool_name, alerts.*.display_name, genie_agents.*.display_name, zero_ops_agents.*.display_name, dashboards.*.display_name, genie_spaces.*.title}
) {
	return prefix + name
}

// A job without a name is "Untitled", unless the presets name it or the configuration writes an
// empty name: the default applies after the prefix, so a prefixed job has a name already.
func setJobName(
	name string, // resources.jobs.*.name
	prefix string, // presets.name_prefix
	written bool, // written
) (
	jobName string, // resources.jobs.*.name
) {
	jobName = prefix + name
	if jobName == "" && !written {
		return "Untitled"
	}
	return jobName
}

// Experiments keep their folder: the prefix goes in front of the last element of the name.
func setPrefixedExperimentName(
	name string, // resources.experiments.*.name
	prefix string, // presets.name_prefix
) (
	prefixedExperimentName string, // resources.experiments.*.name
) {
	dir := path.Dir(name)
	base := path.Base(name)
	if dir == "." {
		return prefix + base
	}
	return dir + "/" + prefix + base
}

// Model serving endpoints and registered models take the prefix normalized to an identifier,
// as their names are used in URLs and three-level names.
func setNormalizedPrefixName(
	name string, // resources.{model_serving_endpoints.*.name, registered_models.*.name}
	prefix string, // presets.name_prefix
) (
	normalizedPrefixName string, // resources.{model_serving_endpoints.*.name, registered_models.*.name}
) {
	return normalizePrefix(prefix) + name
}

// The schema prefix can be turned off with an experimental setting.
func setSchemaName(
	name string, // resources.schemas.*.name
	prefix string, // presets.name_prefix
	skipPrefix bool, // experimental.skip_name_prefix_for_schema
) (
	schemaName string, // resources.schemas.*.name
) {
	if skipPrefix {
		return name
	}
	return normalizePrefix(prefix) + name
}

// A tag the resource sets itself wins over the preset.
func setTags(
	tags map[string]string, // resources.{jobs.*.tags, pipelines.*.tags}
	presetTags []presetTag,
) (
	merged map[string]string, // resources.{jobs.*.tags, pipelines.*.tags}
) {
	if len(presetTags) == 0 {
		return tags
	}
	if tags == nil {
		tags = make(map[string]string, len(presetTags))
	}
	for _, tag := range presetTags {
		if tags[tag.key] == "" {
			tags[tag.key] = tag.value
		}
	}
	return tags
}

// Models and experiments have tags as lists, and add a preset tag only when no tag has its key.
func setModelTags(
	tags []ml.ModelTag, // resources.models.*.tags
	presetTags []presetTag,
) (
	modelTags []ml.ModelTag, // resources.models.*.tags
) {
	return addMissingTags(tags, presetTags)
}

func setExperimentTags(
	tags []ml.ExperimentTag, // resources.experiments.*.tags
	presetTags []presetTag,
) (
	experimentTags []ml.ExperimentTag, // resources.experiments.*.tags
) {
	return addMissingTags(tags, presetTags)
}

// listTag is the type the tag types of the SDK share (ml.ModelTag, ml.ExperimentTag,
// sql.EndpointTagPair), struct tags included, so that one function adds tags to all of them.
type listTag = struct {
	Key             string   `json:"key,omitempty"`
	Value           string   `json:"value,omitempty"`
	ForceSendFields []string `json:"-" url:"-"`
}

// addMissingTags appends each preset tag whose key no tag of the list has.
func addMissingTags[T ~listTag](list []T, presetTags []presetTag) []T {
	for _, p := range presetTags {
		if !slices.ContainsFunc(list, func(t T) bool { return listTag(t).Key == p.key }) {
			list = append(list, T(listTag{Key: p.key, Value: p.value}))
		}
	}
	return list
}

// Custom tags of clusters and pools are normalized the way the tags of the workspace are.
func setCustomTags(
	tags map[string]string, // resources.{clusters.*.custom_tags, instance_pools.*.custom_tags}
	presetTags []presetTag,
	tagging tags.Cloud, // b.Tagging
) (
	customTags map[string]string, // resources.{clusters.*.custom_tags, instance_pools.*.custom_tags}
) {
	if len(presetTags) == 0 {
		return tags
	}
	if tags == nil {
		tags = make(map[string]string, len(presetTags))
	}
	for _, tag := range presetTags {
		key := tagging.NormalizeKey(tag.key)
		if _, ok := tags[key]; !ok {
			tags[key] = tagging.NormalizeValue(tag.value)
		}
	}
	return tags
}

func setWarehouseTags(
	tags sql.EndpointTags, // resources.sql_warehouses.*.tags
	hasTags bool,
	presetTags []presetTag,
	tagging tags.Cloud, // b.Tagging
) (
	warehouseTags sql.EndpointTags, // resources.sql_warehouses.*.tags
	present bool,
) {
	if len(presetTags) == 0 {
		return tags, hasTags
	}
	normalized := make([]presetTag, len(presetTags))
	for i, tag := range presetTags {
		normalized[i] = presetTag{key: tagging.NormalizeKey(tag.key), value: tagging.NormalizeValue(tag.value)}
	}
	tags.CustomTags = addMissingTags(tags.CustomTags, normalized)
	return tags, true
}

// presetPauseStatus is the pause status a trigger preset sets: none when the preset is not set,
// so that a field the preset does not apply to stays as it is.
func presetPauseStatus[T ~string](triggerPauseStatus string, paused, unpaused T) T {
	switch triggerPauseStatus {
	case "":
		return ""
	case config.Unpaused:
		return unpaused
	default:
		return paused
	}
}

// Schedules, continuous and trigger settings are unpaused unless the presets pause them.
func defaultJobPauseStatus(
	status string, // presets.trigger_pause_status
) (
	jobPauseStatus jobs.PauseStatus, // resources.jobs.*.{schedule.pause_status, continuous.pause_status, trigger.pause_status}
) {
	if status == "" {
		return jobs.PauseStatusUnpaused
	}
	return presetPauseStatus(status, jobs.PauseStatusPaused, jobs.PauseStatusUnpaused)
}

// The triggers of a job take the presets' pause status only: they have no default of their own.
func defaultJobTriggersPauseStatus(
	status string, // presets.trigger_pause_status
) (
	jobTriggersPauseStatus jobs.PauseStatus, // resources.jobs.*.triggers[*].pause_status
) {
	return presetPauseStatus(status, jobs.PauseStatusPaused, jobs.PauseStatusUnpaused)
}

// A job runs one run at a time, unless the presets set more or the configuration writes a zero.
func defaultJobMaxConcurrentRuns(
	maxRuns int, // presets.jobs_max_concurrent_runs
	written bool, // written
) (
	jobMaxConcurrentRuns int, // resources.jobs.*.max_concurrent_runs
	present bool,
) {
	switch {
	case maxRuns != 0:
		return maxRuns, true
	case written:
		return 0, true
	}
	return 1, true
}

// Pipelines are not continuous when paused. The SDK deprecates the continuous and development
// fields, but the bundle still accepts them, so presets set them.
func rewritePausedPipelineContinuous(
	continuous bool, // resources.pipelines.*.continuous
	status string, // presets.trigger_pause_status
) (
	pausedPipelineContinuous bool, // resources.pipelines.*.continuous
) {
	if status == config.Paused {
		return false
	}
	return continuous
}

func setPipelineDevelopment(
	development bool, // resources.pipelines.*.development
	preset bool, // presets.pipelines_development
) (
	pipelineDevelopment bool, // resources.pipelines.*.development
) {
	return development || preset
}

func defaultZeroOpsPauseStatus(
	status string, // presets.trigger_pause_status
) (
	zeroOpsPauseStatus zeroops.ZeroOpsAgentPauseStatus, // resources.zero_ops_agents.*.pause_status
) {
	return presetPauseStatus(status, zeroops.ZeroOpsAgentPauseStatusPaused, zeroops.ZeroOpsAgentPauseStatusUnpaused)
}

// Alerts take the pause status of the schedule from the presets, as alerts loaded from files do.
func rewriteAlertSchedule(
	schedule sql.CronSchedule, // resources.alerts.*.schedule
	status string, // presets.trigger_pause_status
) (
	alertSchedule sql.CronSchedule, // resources.alerts.*.schedule
) {
	a := sql.AlertV2{Schedule: schedule}
	mutator.ApplyAlertTriggerPauseStatus(&a, status)
	return a.Schedule
}

// Quality monitors do not support pausing: a paused preset drops their schedule, unless it is
// unpaused. Quality monitors may support the pause property in the future; then an unpaused one
// is kept.
func rewriteQualityMonitorSchedule(
	schedule catalog.MonitorCronSchedule, // resources.quality_monitors.*.schedule
	status string, // presets.trigger_pause_status
) (
	qualityMonitorSchedule catalog.MonitorCronSchedule, // resources.quality_monitors.*.schedule
	present bool,
) {
	return schedule, status != config.Paused || schedule.PauseStatus == catalog.MonitorCronSchedulePauseStatusUnpaused
}

// The schedule's pause status is read-only for data quality monitors, so a paused preset can only
// drop the schedule, as for quality monitors.
func rewriteDataQualitySchedule(
	schedule dataquality.CronSchedule, // resources.data_quality_monitors.*.data_profiling_config.schedule
	status string, // presets.trigger_pause_status
) (
	dataQualitySchedule dataquality.CronSchedule, // resources.data_quality_monitors.*.data_profiling_config.schedule
	present bool,
) {
	return schedule, status != config.Paused || schedule.PauseStatus == dataquality.CronSchedulePauseStatusCronSchedulePauseStatusUnpaused
}

// normalizePrefix turns a prefix like "[dev lennart] " into "dev_lennart_", so that it can be part
// of an identifier. Unicode letters and numbers are kept and other characters are removed.
func normalizePrefix(prefix string) string {
	prefix = strings.ReplaceAll(prefix, "[", "")
	prefix = strings.Trim(prefix, " ")

	// If the prefix ends with a ']', we add an underscore to the end.
	// This makes sure that we get names like "dev_user_endpoint" instead of "dev_userendpoint"
	suffix := ""
	if strings.HasSuffix(prefix, "]") {
		suffix = "_"
	}

	return textutil.NormalizeString(prefix) + suffix
}

// The target modes are development and production.
//
// A development deployment is the current user's: its paths and name prefix name the user, and its
// triggers are not unpaused by default.
//
// A production deployment has no development pipeline, and sets its root path: else two users
// would deploy their own copies. Only a recommendation when the jobs run as another identity or a
// service principal deploys, as then one identity owns the deployment.
//
//spec:locations effective
func checkMode(
	mode config.Mode, // bundle.mode
	presets config.Presets, // presets
	workspace config.Workspace, // workspace
	user *config.User, // workspace.current_user
	target *config.Target, // b.Target
	all config.Resources, // resources
) diag.Diagnostics {
	switch mode {
	case config.Development:
		return developmentModeDiagnostics(presets, workspace, user)
	case config.Production:
		return productionModeDiagnostics(target, user, all)
	}
	return diag.Errorf("unsupported value '%s' specified for 'mode': must be either 'development' or 'production'", mode)
}

func developmentModeDiagnostics(presets config.Presets, workspace config.Workspace, user *config.User) diag.Diagnostics {
	at := func(d diag.Diagnostics, field string) diag.Diagnostics {
		d[0].Paths = []*structpath.PathNode{structpath.MustParsePath(field)}
		return d
	}
	var diags diag.Diagnostics
	if presets.TriggerPauseStatus == config.Unpaused {
		diags = diags.Extend(at(failure("target with 'mode: development' cannot set trigger pause status to UNPAUSED by default", ""), "presets.trigger_pause_status"))
	}
	for _, p := range []struct{ key, value string }{
		{"root_path", workspace.RootPath},
		{"file_path", workspace.FilePath},
		{"resource_path", workspace.ResourcePath},
		{"artifact_path", workspace.ArtifactPath},
		{"state_path", workspace.StatePath},
	} {
		if p.value == "" || strings.HasPrefix(p.value, resources.SnapshotFullPathRef) || strings.Contains(p.value, user.UserName) || strings.Contains(p.value, user.ShortName) {
			continue
		}
		summary := p.key + " must start with '~/' or contain the current username to ensure uniqueness when using 'mode: development'"
		if p.key == "artifact_path" && strings.HasPrefix(p.value, "/Volumes") {
			summary = p.key + " should contain the current username or ${workspace.current_user.short_name} to ensure uniqueness when using 'mode: development'"
		}
		diags = diags.Extend(at(failure(summary, ""), "workspace."+p.key))
		break
	}
	prefix := presets.NamePrefix
	if prefix != "" && !strings.Contains(prefix, user.UserName) && !strings.Contains(prefix, user.ShortName) &&
		(user.DomainFriendlyName == "" || !strings.Contains(prefix, user.DomainFriendlyName)) {
		diags = diags.Extend(at(failure("prefix should contain the current username or ${workspace.current_user.short_name} to ensure uniqueness when using 'mode: development'", ""), "presets.name_prefix"))
	}
	return diags
}

func productionModeDiagnostics(target *config.Target, user *config.User, all config.Resources) diag.Diagnostics {
	for _, pipeline := range all.Pipelines {
		if pipeline.Development { //nolint:staticcheck // SA1019: deprecated in the SDK, still a bundle setting
			return diag.Errorf("target with 'mode: production' cannot include a pipeline with 'development: true'")
		}
	}
	if target != nil && target.Workspace != nil && target.Workspace.RootPath != "" {
		return nil
	}
	runAsSet := true
	for _, job := range all.Jobs {
		if job.RunAs == nil {
			runAsSet = false
			break
		}
	}
	advice := "set 'workspace.root_path' to make sure only one copy is deployed"
	detail := fmt.Sprintf("A common practice is to use a username or principal name in this path, i.e. use\n"+
		"\n"+
		"  root_path: /Workspace/Users/%s/.bundle/${bundle.name}/${bundle.target}", user.UserName)
	if runAsSet || iamutil.IsServicePrincipal(user.User) {
		return diag.Diagnostics{{Severity: diag.Recommendation, Summary: "target with 'mode: production' should " + advice, Detail: detail}}
	}
	return failure("target with 'mode: production' must "+advice, detail)
}
