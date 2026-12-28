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
func rewriteDevelopmentLock(
	ctx context.Context,
	enabled bool, // bundle.deployment.lock.enabled
	hasEnabled bool, // presence
	mode config.Mode, // bundle.mode
) (bool, bool) {
	if mode != config.Development || enabled {
		return enabled, hasEnabled
	}
	log.Infof(ctx, "Development mode: disabling deployment lock since bundle.deployment.lock.enabled is not set to true")
	return false, true
}

// The name prefix carries the short name of the current user, so that developers do not collide.
func defaultNamePrefix(
	_ string, // presets.name_prefix
	mode config.Mode, // bundle.mode
	user *config.User, // workspace.current_user
) string {
	if mode != config.Development {
		return ""
	}
	return "[dev " + user.ShortName + "] "
}

// The dev tag is normalized like the tags of the resources it is added to, so it is set even when
// the configuration sets no tags at all.
func rewriteDevelopmentTags(
	tags map[string]string, // presets.tags
	_ bool, // presence
	mode config.Mode, // bundle.mode
	user *config.User, // workspace.current_user
	tagging tags.Cloud, // b.Tagging
) map[string]string {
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
	_ int, // presets.jobs_max_concurrent_runs
	mode config.Mode, // bundle.mode
) int {
	if mode != config.Development {
		return 0
	}
	return developmentConcurrentRuns
}

func defaultTriggerPauseStatus(
	_ string, // presets.trigger_pause_status
	mode config.Mode, // bundle.mode
) string {
	if mode != config.Development {
		return ""
	}
	return config.Paused
}

// Development mode develops pipelines unless the target turns it off.
func rewritePipelinesDevelopmentPreset(
	development bool, // presets.pipelines_development
	hasDevelopment bool, // presence
	mode config.Mode, // bundle.mode
) (bool, bool) {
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
func rewritePrefixedName(
	name string, // resources.{jobs.*.name, pipelines.*.name, cluster_policies.*.name, sql_warehouses.*.name, models.*.name, clusters.*.cluster_name, instance_pools.*.instance_pool_name, alerts.*.display_name, genie_agents.*.display_name, zero_ops_agents.*.display_name, dashboards.*.display_name, genie_spaces.*.title}
	_ bool, // presence
	prefix string, // presets.name_prefix
) string {
	return prefix + name
}

// Experiments keep their folder: the prefix goes in front of the last element of the name.
func rewritePrefixedExperimentName(
	name string, // resources.experiments.*.name
	_ bool, // presence
	prefix string, // presets.name_prefix
) string {
	dir := path.Dir(name)
	base := path.Base(name)
	if dir == "." {
		return prefix + base
	}
	return dir + "/" + prefix + base
}

// Model serving endpoints and registered models take the prefix normalized to an identifier,
// as their names are used in URLs and three-level names.
func rewriteNormalizedPrefixName(
	name string, // resources.{model_serving_endpoints.*.name, registered_models.*.name}
	_ bool, // presence
	prefix string, // presets.name_prefix
) string {
	return normalizePrefix(prefix) + name
}

// The schema prefix can be turned off with an experimental setting.
func rewriteSchemaName(
	name string, // resources.schemas.*.name
	_ bool, // presence
	prefix string, // presets.name_prefix
	skipPrefix bool, // experimental.skip_name_prefix_for_schema
) string {
	if skipPrefix {
		return name
	}
	return normalizePrefix(prefix) + name
}

// A tag the resource sets itself wins over the preset.
func rewriteTags(
	tags map[string]string, // resources.{jobs.*.tags, pipelines.*.tags}
	_ bool, // presence
	presetTags []presetTag,
) map[string]string {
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
func rewriteModelTags(
	tags []ml.ModelTag, // resources.models.*.tags
	_ bool, // presence
	presetTags []presetTag,
) []ml.ModelTag {
	return addMissingTags(tags, presetTags)
}

func rewriteExperimentTags(
	tags []ml.ExperimentTag, // resources.experiments.*.tags
	_ bool, // presence
	presetTags []presetTag,
) []ml.ExperimentTag {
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
func rewriteCustomTags(
	tags map[string]string, // resources.{clusters.*.custom_tags, instance_pools.*.custom_tags}
	_ bool, // presence
	presetTags []presetTag,
	tagging tags.Cloud, // b.Tagging
) map[string]string {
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

func rewriteWarehouseTags(
	tags sql.EndpointTags, // resources.sql_warehouses.*.tags
	hasTags bool, // presence
	presetTags []presetTag,
	tagging tags.Cloud, // b.Tagging
) (sql.EndpointTags, bool) {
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

func defaultJobPauseStatus(
	_ jobs.PauseStatus, // resources.jobs.*.{schedule.pause_status, continuous.pause_status, trigger.pause_status, triggers[*].pause_status}
	status string, // presets.trigger_pause_status
) jobs.PauseStatus {
	return presetPauseStatus(status, jobs.PauseStatusPaused, jobs.PauseStatusUnpaused)
}

func defaultJobMaxConcurrentRuns(
	_ int, // resources.jobs.*.max_concurrent_runs
	maxRuns int, // presets.jobs_max_concurrent_runs
) int {
	return maxRuns
}

// Pipelines are not continuous when paused. The SDK deprecates the continuous and development
// fields, but the bundle still accepts them, so presets set them.
func rewritePausedPipelineContinuous(
	continuous bool, // resources.pipelines.*.continuous
	status string, // presets.trigger_pause_status
) bool {
	if status == config.Paused {
		return false
	}
	return continuous
}

func rewritePipelineDevelopment(
	development bool, // resources.pipelines.*.development
	_ bool, // presence
	preset bool, // presets.pipelines_development
) bool {
	return development || preset
}

func defaultZeroOpsPauseStatus(
	_ zeroops.ZeroOpsAgentPauseStatus, // resources.zero_ops_agents.*.pause_status
	status string, // presets.trigger_pause_status
) zeroops.ZeroOpsAgentPauseStatus {
	return presetPauseStatus(status, zeroops.ZeroOpsAgentPauseStatusPaused, zeroops.ZeroOpsAgentPauseStatusUnpaused)
}

// Alerts take the pause status of the schedule from the presets, as alerts loaded from files do.
func rewriteAlertSchedule(
	schedule sql.CronSchedule, // resources.alerts.*.schedule
	status string, // presets.trigger_pause_status
) sql.CronSchedule {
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
) (catalog.MonitorCronSchedule, bool) {
	return schedule, status != config.Paused || schedule.PauseStatus == catalog.MonitorCronSchedulePauseStatusUnpaused
}

// The schedule's pause status is read-only for data quality monitors, so a paused preset can only
// drop the schedule, as for quality monitors.
func rewriteDataQualitySchedule(
	schedule dataquality.CronSchedule, // resources.data_quality_monitors.*.data_profiling_config.schedule
	status string, // presets.trigger_pause_status
) (dataquality.CronSchedule, bool) {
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
