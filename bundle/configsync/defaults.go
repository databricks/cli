package configsync

import (
	_ "embed"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/databricks/cli/bundle/direct/dresources"
	"go.yaml.in/yaml/v4"
)

//go:embed defaults.yml
var syncRulesYAML []byte

var loadSyncRules = sync.OnceValue(func() map[string]dresources.ResourceLifecycleConfig {
	var cfg dresources.Config
	if err := yaml.Unmarshal(syncRulesYAML, &cfg); err != nil {
		panic(fmt.Errorf("defaults.yml: %w", err))
	}
	return cfg.Resources
})

// syncRules returns the rules in defaults.yml for a resource type. In a job with git_source an
// unset notebook source is GIT, so WORKSPACE is the user's pick there and is kept.
func syncRules(resourceType string, gitSource bool) *dresources.ResourceLifecycleConfig {
	rc := loadSyncRules()[resourceType]
	if gitSource {
		rc.BackendDefaults = slices.DeleteFunc(slices.Clone(rc.BackendDefaults), func(rule dresources.BackendDefaultRule) bool {
			return strings.HasSuffix(rule.Field.String(), "notebook_task.source")
		})
	}
	return &rc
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
	"resources.zero_ops_agents.*.display_name",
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
