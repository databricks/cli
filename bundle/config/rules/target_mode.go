package rules

import (
	"context"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/tags"
)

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
//spec:arg user workspace.current_user@raw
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
//spec:arg user workspace.current_user@raw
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
