package configsync

import (
	"reflect"
	"strings"
)

type skipAlways struct{}

var (
	alwaysSkip            = skipAlways{}
	noAlertForSkippedRuns = map[string]any{"no_alert_for_skipped_runs": false}
)

// serverSideDefaults lists the fields config-remote-sync never writes back that the
// resource configs in bundle/direct/dresources/configs do not cover, because a rule there
// would also change what deploy does. Fields mapped to alwaysSkip are skipped whatever
// their value; the others only when the config does not set them and the remote value
// equals the one given.
var serverSideDefaults = map[string]any{
	// Set by the CLI on every deploy, not by the user: metadata.AnnotateJobs and
	// AnnotatePipelines write edit_mode and deployment kind + metadata_file_path, and the
	// Deployment Metadata Service sets deployment_id + version_id (validate.ValidateDeploymentFields
	// rejects those two in config). Deploy still resets a remote change to them, so they
	// cannot be ignore_remote_changes.
	"resources.jobs.*.edit_mode":         alwaysSkip,
	"resources.jobs.*.deployment.*":      alwaysSkip,
	"resources.pipelines.*.deployment.*": alwaysSkip,

	// etag is output-only, but deploy detects remote edits by it: OverrideChangeDesc turns
	// etag drift into an update. An ignore_remote_changes rule would not stop that, and it
	// would change how the plan labels the change.
	"resources.dashboards.*.etag": alwaysSkip,

	// published is a state-only field: DoRead derives it from the publish lifecycle, and
	// deploy republishes when it reads false.
	"resources.dashboards.*.published": alwaysSkip,

	// Jobs API defaults. Unlike the empty and zero values in jobs.yml, the deploy planner
	// does not treat these as empty, so a rule there would stop deploy from reporting them.
	"resources.jobs.*.performance_target":                              "PERFORMANCE_OPTIMIZED",
	"resources.jobs.*.email_notifications":                             noAlertForSkippedRuns,
	"resources.jobs.*.tasks[*].email_notifications":                    noAlertForSkippedRuns,
	"resources.jobs.*.tasks[*].for_each_task.task.email_notifications": noAlertForSkippedRuns,

	// The backend fills in a user name. No value can be pinned in a backend default, so a
	// rule could not leave it out of a cluster added in the UI.
	"resources.jobs.*.tasks[*].new_cluster.single_user_name":                    alwaysSkip,
	"resources.jobs.*.tasks[*].for_each_task.task.new_cluster.single_user_name": alwaysSkip,
	"resources.jobs.*.job_clusters[*].new_cluster.single_user_name":             alwaysSkip,

	// The backend default depends on the workspace, so jobs.yml skips any value and
	// clusters.yml leaves the field to ResourceCluster.OverrideChangeDesc. Only SINGLE_USER
	// is known to be the backend's own: other modes, such as USER_ISOLATION, are picked in
	// the UI's access mode field, so they are written back.
	"resources.jobs.*.tasks[*].new_cluster.data_security_mode":                    "SINGLE_USER",
	"resources.jobs.*.tasks[*].for_each_task.task.new_cluster.data_security_mode": "SINGLE_USER",
	"resources.jobs.*.job_clusters[*].new_cluster.data_security_mode":             "SINGLE_USER",
	"resources.clusters.*.data_security_mode":                                     "SINGLE_USER",
}

// shouldSkipField checks if a field should be skipped in change detection.
// When hasConfigValue is true (field is set in config or saved state), only
// "always skip" fields are skipped. Backend defaults are only skipped when the
// field is not in config/state, matching the behavior of shouldSkipBackendDefault
// in the direct deployment engine.
func shouldSkipField(path string, value any, hasConfigValue bool) bool {
	for pattern, expected := range serverSideDefaults {
		if matchPattern(pattern, path) {
			if _, ok := expected.(skipAlways); ok {
				return true
			}
			if hasConfigValue {
				return false
			}
			return reflect.DeepEqual(value, expected)
		}
	}
	return false
}

// hasNestedServerSideDefault reports whether a serverSideDefaults entry names a field
// inside the value at path.
func hasNestedServerSideDefault(path string) bool {
	pathParts := strings.Split(path, ".")
	for pattern := range serverSideDefaults {
		patternParts := strings.Split(pattern, ".")
		if len(patternParts) > len(pathParts) && matchParts(patternParts[:len(pathParts)], pathParts) {
			return true
		}
	}
	return false
}

func matchPattern(pattern, path string) bool {
	patternParts := strings.Split(pattern, ".")
	pathParts := strings.Split(path, ".")
	return matchParts(patternParts, pathParts)
}

func matchParts(patternParts, pathParts []string) bool {
	if len(patternParts) == 0 && len(pathParts) == 0 {
		return true
	}
	if len(patternParts) == 0 || len(pathParts) == 0 {
		return false
	}

	patternPart := patternParts[0]
	pathPart := pathParts[0]

	if patternPart == "*" {
		return matchParts(patternParts[1:], pathParts[1:])
	}

	if strings.Contains(patternPart, "[*]") {
		prefix, _, _ := strings.Cut(patternPart, "[*]")

		if strings.HasPrefix(pathPart, prefix) && strings.Contains(pathPart, "[") {
			return matchParts(patternParts[1:], pathParts[1:])
		}
		return false
	}

	if patternPart == pathPart {
		return matchParts(patternParts[1:], pathParts[1:])
	}

	return false
}

// resetValues contains all values that should be used to reset CLI-defaulted fields.
// If CLI-defaulted field is changed on remote and should be disabled (e.g. queueing disabled -> remote field is nil)
// we can't define it in the config as "null" because CLI default will be applied again.
var resetValues = map[string]any{
	"resources.jobs.*.queue": map[string]any{
		"enabled": false,
	},
}

func resetValueIfNeeded(path string, value any) any {
	for pattern, expected := range resetValues {
		if matchPattern(pattern, path) {
			return expected
		}
	}
	return value
}

// prefixedNameFields lists resource name field patterns where the name prefix
// (e.g. "[dev user] ") is applied during deployment and should be stripped
// when syncing remote changes back to config.
var prefixedNameFields = []string{
	"resources.jobs.*.name",
	"resources.pipelines.*.name",
	"resources.dashboards.*.display_name",
}

// stripNamePrefix strips the configured name prefix from name field values
// so that the raw (unprefixed) name is written back to the config YAML.
func stripNamePrefix(path string, value any, prefix string) any {
	if prefix == "" {
		return value
	}

	s, ok := value.(string)
	if !ok {
		return value
	}

	for _, pattern := range prefixedNameFields {
		if matchPattern(pattern, path) {
			return strings.TrimPrefix(s, prefix)
		}
	}

	return value
}
