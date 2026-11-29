package configsync

import (
	"fmt"
	"reflect"
	"slices"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/libs/structs/structpath"
)

// applyLifecycle applies the direct engine's lifecycle metadata, and config-remote-sync's own
// rules in defaults.yml, to a change, whatever action the plan gave it, and returns nil when
// nothing is left to sync. The plan action is not enough on its own: it is still an update when
// the config has an undeployed edit to such a field, or when a resource's OverrideChangeDesc
// promotes it (a genie space etag). gitSource reports whether the job has git_source.
//
// A remote value under ignore_remote_changes (output-only, input-only or backend-managed)
// is never written back, and neither is a backend default the config does not set. When
// the plan reports a whole object, such as a task added in the UI, these fields are left out
// of it, and the change is skipped if nothing else differs. Inside such an object, only
// defaults pinned to allowed values are left out, and only when the config does not set them:
// a field like node_type_id may be what the user picked in the UI. A field the config sets
// keeps its config value when it is ignored, so replacing the whole object does not drop it.
func applyLifecycle(resourceKey, fieldPath string, cd *deployplan.ChangeDesc, gitSource bool) (*deployplan.ChangeDesc, error) {
	path, err := structpath.ParsePath(fieldPath)
	if err != nil {
		return nil, err
	}
	resourceType := config.GetResourceTypeFromKey(resourceKey)
	backendDefault := cd.New == nil && cd.Remote != nil && !isJobRunAsPath(resourceKey+"."+fieldPath)
	remoteValue, err := normalizeValue(cd.Remote)
	if err != nil {
		return nil, fmt.Errorf("failed to normalize remote value: %w", err)
	}

	var f nestedFieldFilter
	for _, rc := range []*dresources.ResourceLifecycleConfig{
		dresources.GetResourceConfig(resourceType),
		dresources.GetGeneratedResourceConfig(resourceType),
		syncRules(resourceType, gitSource),
	} {
		for _, rule := range rc.IgnoreRemoteChanges {
			if path.HasPatternPrefix(rule.Field) {
				return nil, nil
			}
			if isNestedPattern(path, rule.Field) {
				f.ignored = append(f.ignored, rule.Field)
			}
		}
		if backendDefault && remoteValue != nil && rc.IsBackendDefault(path, remoteValue) {
			return nil, nil
		}
		for _, rule := range rc.BackendDefaults {
			if len(rule.Values) > 0 && isNestedPattern(path, rule.Field) {
				f.defaults.BackendDefaults = append(f.defaults.BackendDefaults, rule)
			}
		}
	}
	if len(f.ignored) == 0 && len(f.defaults.BackendDefaults) == 0 {
		return cd, nil
	}

	newValue, err := normalizeValue(cd.New)
	if err != nil {
		return nil, fmt.Errorf("failed to normalize config value: %w", err)
	}
	remoteValue = f.syncValue(path, remoteValue, newValue)
	if reflect.DeepEqual(stripFields(path, newValue, f.isIgnored), stripFields(path, remoteValue, f.isIgnored)) {
		return nil, nil
	}

	synced := *cd
	synced.Remote = remoteValue
	return &synced, nil
}

// isNestedPattern reports whether pattern names a field inside the value at path.
func isNestedPattern(path *structpath.PathNode, pattern *structpath.PatternNode) bool {
	return pattern.Len() > path.Len() && path.HasPatternPrefix(pattern.Prefix(path.Len()))
}

// nestedFieldFilter holds the lifecycle rules that name fields inside a whole-object change.
type nestedFieldFilter struct {
	ignored  []*structpath.PatternNode
	defaults dresources.ResourceLifecycleConfig
}

// syncValue returns remote, the normalized remote value at path, as it is written back over
// config, the normalized config value there. An ignored field keeps the config's value, or is
// left out when the config does not set it. A backend default is left out unless the config
// sets the field, and one the config sets but the remote leaves out keeps the config's value.
// A map left empty only by dropping fields becomes nil.
func (f *nestedFieldFilter) syncValue(path *structpath.PathNode, remote, config any) any {
	switch r := remote.(type) {
	case map[string]any:
		c, _ := config.(map[string]any)
		result := make(map[string]any, len(r))
		for key, val := range r {
			child := structpath.NewStringKey(path, key)
			configVal, configured := c[key]
			if f.isIgnored(child, val) {
				if configured {
					result[key] = configVal
				}
				continue
			}
			if !configured && val != nil && f.defaults.IsBackendDefault(child, val) {
				continue
			}
			if s := f.syncValue(child, val, configVal); s != nil || val == nil {
				result[key] = s
			}
		}
		for key, configVal := range c {
			if _, ok := r[key]; ok {
				continue
			}
			// The remote leaves out ignored fields it does not return and defaults it does not
			// spell out, such as disabled: false.
			child := structpath.NewStringKey(path, key)
			if f.isIgnored(child, configVal) || (configVal != nil && f.defaults.IsBackendDefault(child, configVal)) {
				result[key] = configVal
			}
		}
		if len(result) == 0 && len(r) > 0 {
			return nil
		}
		return result
	case []any:
		c, _ := config.([]any)
		pairs := f.pairElements(path, r, c)
		result := make([]any, len(r))
		for i, elem := range r {
			result[i] = f.syncValue(structpath.NewIndex(path, i), elem, pairs[i])
		}
		return result
	}
	return remote
}

// pairElements returns, for each remote element of the list at path, the config element it
// stands for: one that matches it apart from ignored fields, else one with the same name. Pairing
// by index would move config values to another element once one is added or removed.
func (f *nestedFieldFilter) pairElements(path *structpath.PathNode, remote, config []any) []any {
	pairs := make([]any, len(remote))
	paired := make([]bool, len(config))
	match := func(same func(i, j int) bool) {
		for i := range remote {
			if pairs[i] != nil {
				continue
			}
			for j := range config {
				if !paired[j] && same(i, j) {
					pairs[i], paired[j] = config[j], true
					break
				}
			}
		}
	}
	match(func(i, j int) bool {
		child := structpath.NewIndex(path, i)
		return reflect.DeepEqual(stripFields(child, config[j], f.isIgnored), stripFields(child, remote[i], f.isIgnored))
	})
	match(func(i, j int) bool {
		r, _ := remote[i].(map[string]any)
		c, _ := config[j].(map[string]any)
		name, ok := r["name"].(string)
		return ok && name != "" && c["name"] == name
	})
	return pairs
}

func (f *nestedFieldFilter) isIgnored(path *structpath.PathNode, _ any) bool {
	return slices.ContainsFunc(f.ignored, path.HasPatternPrefix)
}

// stripFields drops the fields of value, the normalized value at path, for which drop
// returns true. A map left empty only by dropping fields becomes nil.
func stripFields(path *structpath.PathNode, value any, drop func(*structpath.PathNode, any) bool) any {
	switch v := value.(type) {
	case map[string]any:
		result := make(map[string]any, len(v))
		for key, val := range v {
			child := structpath.NewStringKey(path, key)
			if drop(child, val) {
				continue
			}
			if s := stripFields(child, val, drop); s != nil || val == nil {
				result[key] = s
			}
		}
		if len(result) == 0 && len(v) > 0 {
			return nil
		}
		return result
	case []any:
		result := make([]any, len(v))
		for i, elem := range v {
			result[i] = stripFields(structpath.NewIndex(path, i), elem, drop)
		}
		return result
	}
	return value
}
