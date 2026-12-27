package rules

import (
	"cmp"
	"context"
	"path"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/mutator"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/log"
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
//
//spec:rewrite bundle.deployment.lock.enabled
//spec:arg mode bundle.mode
func developmentLockEnabled(ctx context.Context, value *bool, valuePresent bool, mode config.Mode) *bool {
	if mode != config.Development || config.IsExplicitlyEnabled(value) {
		return value
	}
	log.Infof(ctx, "Development mode: disabling deployment lock since bundle.deployment.lock.enabled is not set to true")
	return new(false)
}

// The name prefix carries the short name of the current user, so that developers do not collide.
//
//spec:default presets.name_prefix
//spec:arg mode bundle.mode
//spec:arg user workspace.current_user
func developmentNamePrefix(mode config.Mode, user *config.User) string {
	if mode != config.Development {
		return ""
	}
	return "[dev " + user.ShortName + "] "
}

// The dev tag is normalized like the tags of the resources it is added to, so it is set even when
// the configuration sets no tags at all.
//
//spec:rewrite presets.tags
//spec:arg mode bundle.mode
//spec:arg user workspace.current_user
//spec:arg tagging b.Tagging
func developmentTags(value map[string]string, valuePresent bool, mode config.Mode, user *config.User, tagging tags.Cloud) map[string]string {
	if mode != config.Development {
		return value
	}
	if value == nil {
		value = map[string]string{}
	}
	if _, ok := value["dev"]; !ok {
		value["dev"] = tagging.NormalizeValue(user.ShortName)
	}
	return value
}

//spec:default presets.jobs_max_concurrent_runs
//spec:arg mode bundle.mode
func developmentJobsMaxConcurrentRuns(mode config.Mode) int {
	if mode != config.Development {
		return 0
	}
	return developmentConcurrentRuns
}

//spec:default presets.trigger_pause_status
//spec:arg mode bundle.mode
func developmentTriggerPauseStatus(mode config.Mode) string {
	if mode != config.Development {
		return ""
	}
	return config.Paused
}

//spec:rewrite presets.pipelines_development
//spec:arg mode bundle.mode
func developmentPipelinesDevelopment(value *bool, valuePresent bool, mode config.Mode) *bool {
	if mode != config.Development || config.IsExplicitlyDisabled(value) {
		return value
	}
	return new(true)
}

// The presets apply to a resource once, when it is added: from YAML before the Python code runs,
// and to the resources the Python code adds.

// presetTag is one tag of the presets.
type presetTag struct{ key, value string }

// presetTags lists the tags of the presets in the order of their keys, so that the tags added to
// a resource are in a stable order.
//
//spec:let
//spec:arg tagsByKey presets.tags
func presetTags(tagsByKey map[string]string) []presetTag {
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
//spec:arg namePrefix presets.name_prefix
func presetsNamePrefixIsSet(namePrefix string) *bool {
	return new(namePrefix != "")
}

//spec:check presets.trigger_pause_status
func validTriggerPauseStatus(value string, location diag.Location) diag.Diagnostics {
	if value == "" || value == config.Paused || value == config.Unpaused {
		return nil
	}
	return diag.Diagnostics{{
		Summary:   "Invalid value for trigger_pause_status, should be PAUSED or UNPAUSED",
		Severity:  diag.Error,
		Locations: []diag.Location{location},
	}}
}

// The prefix goes in front of every name, including an empty one, as the presets always did.
//
//spec:rewrite resources.{jobs.*.name, pipelines.*.name, cluster_policies.*.name, sql_warehouses.*.name, models.*.name, clusters.*.cluster_name, instance_pools.*.instance_pool_name}
//spec:arg prefix presets.name_prefix
func prefixedName(value string, valuePresent bool, prefix string) string {
	return prefix + value
}

//spec:rewrite resources.{alerts.*.display_name, genie_agents.*.display_name, zero_ops_agents.*.display_name}
//spec:arg prefix presets.name_prefix
func prefixedDisplayName(value string, valuePresent bool, prefix string) string {
	return prefix + value
}

//spec:rewrite resources.{dashboards.*.display_name, genie_spaces.*.title}
//spec:arg prefix presets.name_prefix
func prefixedTitle(value string, valuePresent bool, prefix string) string {
	return prefix + value
}

// Experiments keep their folder: the prefix goes in front of the last element of the name.
//
//spec:rewrite resources.experiments.*.name
//spec:arg prefix presets.name_prefix
func prefixedExperimentName(value string, valuePresent bool, prefix string) string {
	dir := path.Dir(value)
	base := path.Base(value)
	if dir == "." {
		return prefix + base
	}
	return dir + "/" + prefix + base
}

// Model serving endpoints and registered models take the prefix normalized to an identifier,
// as their names are used in URLs and three-level names.
//
//spec:rewrite resources.{model_serving_endpoints.*.name, registered_models.*.name}
//spec:arg prefix presets.name_prefix
func normalizedPrefixName(value string, valuePresent bool, prefix string) string {
	return normalizePrefix(prefix) + value
}

// The schema prefix can be turned off with an experimental setting.
//
//spec:rewrite resources.schemas.*.name
//spec:arg prefix presets.name_prefix
//spec:arg skipNamePrefix experimental.skip_name_prefix_for_schema
func normalizedSchemaName(value string, valuePresent bool, prefix string, skipNamePrefix *bool) string {
	if config.IsExplicitlyEnabled(skipNamePrefix) {
		return value
	}
	return normalizePrefix(prefix) + value
}

// A tag the resource sets itself wins over the preset.
//
//spec:rewrite resources.{jobs.*.tags, pipelines.*.tags}
func mergeTags(value map[string]string, valuePresent bool, presetTags []presetTag) map[string]string {
	if len(presetTags) == 0 {
		return value
	}
	if value == nil {
		value = make(map[string]string, len(presetTags))
	}
	for _, tag := range presetTags {
		if value[tag.key] == "" {
			value[tag.key] = tag.value
		}
	}
	return value
}

// Models and experiments have tags as lists, and add a preset tag only when no tag has its key.
//
//spec:rewrite resources.models.*.tags
func modelTags(value []ml.ModelTag, valuePresent bool, presetTags []presetTag) []ml.ModelTag {
	for _, tag := range presetTags {
		exists := slices.ContainsFunc(value, func(t ml.ModelTag) bool { return t.Key == tag.key })
		if !exists {
			value = append(value, ml.ModelTag{Key: tag.key, Value: tag.value})
		}
	}
	return value
}

//spec:rewrite resources.experiments.*.tags
func experimentTags(value []ml.ExperimentTag, valuePresent bool, presetTags []presetTag) []ml.ExperimentTag {
	for _, tag := range presetTags {
		exists := slices.ContainsFunc(value, func(t ml.ExperimentTag) bool { return t.Key == tag.key })
		if !exists {
			value = append(value, ml.ExperimentTag{Key: tag.key, Value: tag.value})
		}
	}
	return value
}

// Custom tags of clusters and pools are normalized the way the tags of the workspace are.
//
//spec:rewrite resources.{clusters.*.custom_tags, instance_pools.*.custom_tags}
//spec:arg tagging b.Tagging
func mergeCustomTags(value map[string]string, valuePresent bool, presetTags []presetTag, tagging tags.Cloud) map[string]string {
	if len(presetTags) == 0 {
		return value
	}
	if value == nil {
		value = make(map[string]string, len(presetTags))
	}
	for _, tag := range presetTags {
		key := tagging.NormalizeKey(tag.key)
		if _, ok := value[key]; !ok {
			value[key] = tagging.NormalizeValue(tag.value)
		}
	}
	return value
}

//spec:rewrite resources.sql_warehouses.*.tags
//spec:arg tagging b.Tagging
func warehouseTags(value *sql.EndpointTags, valuePresent bool, presetTags []presetTag, tagging tags.Cloud) *sql.EndpointTags {
	if len(presetTags) == 0 {
		return value
	}
	if value == nil {
		value = &sql.EndpointTags{}
	}
	for _, tag := range presetTags {
		key := tagging.NormalizeKey(tag.key)
		exists := slices.ContainsFunc(value.CustomTags, func(p sql.EndpointTagPair) bool { return p.Key == key })
		if !exists {
			value.CustomTags = append(value.CustomTags, sql.EndpointTagPair{Key: key, Value: tagging.NormalizeValue(tag.value)})
		}
	}
	return value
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

//spec:default resources.jobs.*.{schedule.pause_status, continuous.pause_status, trigger.pause_status, triggers[*].pause_status}
//spec:arg triggerPauseStatus presets.trigger_pause_status
func jobPauseStatus(triggerPauseStatus string) jobs.PauseStatus {
	return presetPauseStatus(triggerPauseStatus, jobs.PauseStatusPaused, jobs.PauseStatusUnpaused)
}

//spec:default resources.jobs.*.max_concurrent_runs
//spec:arg jobsMaxConcurrentRuns presets.jobs_max_concurrent_runs
func jobMaxConcurrentRuns(jobsMaxConcurrentRuns int) int {
	return jobsMaxConcurrentRuns
}

// Pipelines are not continuous when paused. The SDK deprecates the continuous and development
// fields, but the bundle still accepts them, so presets set them.
//
//spec:rewrite resources.pipelines.*.continuous
//spec:arg triggerPauseStatus presets.trigger_pause_status
func pausedPipelineContinuous(value, valuePresent bool, triggerPauseStatus string) bool {
	if triggerPauseStatus == config.Paused {
		return false
	}
	return value
}

//spec:rewrite resources.pipelines.*.development
//spec:arg pipelinesDevelopment presets.pipelines_development
func pipelineDevelopment(value, valuePresent bool, pipelinesDevelopment *bool) bool {
	return value || config.IsExplicitlyEnabled(pipelinesDevelopment)
}

//spec:default resources.zero_ops_agents.*.pause_status
//spec:arg triggerPauseStatus presets.trigger_pause_status
func zeroOpsPauseStatus(triggerPauseStatus string) zeroops.ZeroOpsAgentPauseStatus {
	return presetPauseStatus(triggerPauseStatus, zeroops.ZeroOpsAgentPauseStatusPaused, zeroops.ZeroOpsAgentPauseStatusUnpaused)
}

// Alerts take the pause status of the schedule from the presets, as alerts loaded from files do.
//
//spec:rewrite resources.alerts.*.schedule
//spec:arg triggerPauseStatus presets.trigger_pause_status
func alertSchedule(value sql.CronSchedule, valuePresent bool, triggerPauseStatus string) sql.CronSchedule {
	a := sql.AlertV2{Schedule: value}
	mutator.ApplyAlertTriggerPauseStatus(&a, triggerPauseStatus)
	return a.Schedule
}

// Quality monitors do not support pausing: a paused preset drops their schedule, unless it is
// unpaused. Quality monitors may support the pause property in the future; then an unpaused one
// is kept.
//
//spec:rewrite resources.quality_monitors.*.schedule
//spec:arg triggerPauseStatus presets.trigger_pause_status
func pausedQualityMonitorSchedule(value *catalog.MonitorCronSchedule, triggerPauseStatus string) *catalog.MonitorCronSchedule {
	if triggerPauseStatus == config.Paused && value.PauseStatus != catalog.MonitorCronSchedulePauseStatusUnpaused {
		return nil
	}
	return value
}

// The schedule's pause status is read-only for data quality monitors, so a paused preset can only
// drop the schedule, as for quality monitors.
//
//spec:rewrite resources.data_quality_monitors.*.data_profiling_config.schedule
//spec:arg triggerPauseStatus presets.trigger_pause_status
func pausedDataQualitySchedule(value *dataquality.CronSchedule, triggerPauseStatus string) *dataquality.CronSchedule {
	if triggerPauseStatus == config.Paused && value.PauseStatus != dataquality.CronSchedulePauseStatusCronSchedulePauseStatusUnpaused {
		return nil
	}
	return value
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
