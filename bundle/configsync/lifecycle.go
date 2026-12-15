package configsync

import (
	"errors"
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
// is never written back, and neither is a backend default the config does not set. An empty
// default the config sets, such as disabled: false, is kept when the remote leaves it out.
// When the plan reports a whole object, these fields are left out of it, and the change is
// skipped if nothing else differs. Inside the object, only defaults pinned to allowed values
// are left out, since a field like node_type_id may be what the user picked in the UI, and only
// those the config does not set in it: a map an earlier sync saved and no deploy has recorded
// yet must not get its pinned defaults back. A value both sides hold that the plan reports as a
// whole, such as a list whose length changed, would lose the ignored fields the config sets in
// it, so such a change returns errConfigOnlyFields with the change stripped of those fields.
func applyLifecycle(resourceKey, fieldPath string, cd *deployplan.ChangeDesc, gitSource bool) (*deployplan.ChangeDesc, error) {
	path, err := structpath.ParsePath(fieldPath)
	if err != nil {
		return nil, err
	}
	resourceType := config.GetResourceTypeFromKey(resourceKey)
	backendDefault := cd.New == nil && cd.Remote != nil && !isJobRunAsPath(resourceKey+"."+fieldPath)
	newValue, err := normalizeValue(cd.New)
	if err != nil {
		return nil, fmt.Errorf("failed to normalize config value: %w", err)
	}
	remoteValue, err := normalizeValue(cd.Remote)
	if err != nil {
		return nil, fmt.Errorf("failed to normalize remote value: %w", err)
	}
	// A zero scalar, such as false, normalizes to nil.
	configValue := newValue
	if configValue == nil {
		configValue = cd.New
	}

	var f nestedFieldFilter
	sync := syncRules(resourceType, gitSource)
	for _, rc := range []*dresources.ResourceLifecycleConfig{
		dresources.GetResourceConfig(resourceType),
		dresources.GetGeneratedResourceConfig(resourceType),
		sync,
	} {
		for _, rule := range rc.IgnoreRemoteChanges {
			if path.HasPatternPrefix(rule.Field) {
				return nil, nil
			}
			if isNestedPattern(path, rule.Field) {
				f.ignored = append(f.ignored, rule.Field)
				if rc != sync {
					f.ignoredByResource = append(f.ignoredByResource, rule.Field)
				}
			}
		}
		if backendDefault && remoteValue != nil && rc.IsBackendDefault(path, remoteValue) {
			return nil, nil
		}
		if cd.New != nil && remoteValue == nil && isEmptyValue(configValue) && isPinnedDefault(rc, path, configValue) {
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

	configOnly := remoteValue != nil && setsField(path, newValue, f.dropFromConfig)
	f.configFields = map[string]bool{}
	addFieldPaths(f.configFields, path, newValue)
	keepNew, keepRemote := f.keepsObject(path, newValue), f.keepsObject(path, remoteValue)
	newValue = stripFields(path, newValue, f.dropFromConfig)
	remoteValue = stripFields(path, remoteValue, f.dropFromRemote)
	if keepNew {
		newValue = map[string]any{}
	}
	if keepRemote {
		remoteValue = map[string]any{}
	}
	if !configOnly && reflect.DeepEqual(newValue, remoteValue) {
		return nil, nil
	}

	stripped := *cd
	stripped.New = newValue
	stripped.Remote = remoteValue
	if configOnly {
		return &stripped, errConfigOnlyFields
	}
	return &stripped, nil
}

var errConfigOnlyFields = errors.New("replacing it as a whole would drop fields only the config sets")

// isPinnedDefault reports whether value, the config's value at path, is one of the values a
// backend default rule of rc pins for it.
func isPinnedDefault(rc *dresources.ResourceLifecycleConfig, path *structpath.PathNode, value any) bool {
	pinned := dresources.ResourceLifecycleConfig{BackendDefaults: slices.DeleteFunc(slices.Clone(rc.BackendDefaults), func(rule dresources.BackendDefaultRule) bool {
		return len(rule.Values) == 0
	})}
	return pinned.IsBackendDefault(path, value)
}

// isEmptyValue reports whether value, a value the config sets, is false, zero, an empty string
// or a normalized map of such values. The API leaves such values out.
func isEmptyValue(value any) bool {
	if m, ok := value.(map[string]any); ok {
		for _, val := range m {
			if !isEmptyValue(val) {
				return false
			}
		}
		return true
	}
	v := reflect.ValueOf(value)
	switch v.Kind() {
	case reflect.Bool, reflect.String, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Float32, reflect.Float64:
		return v.IsZero()
	default:
		return false
	}
}

// setsField reports whether value, the normalized value at path, holds a field for which match
// returns true.
func setsField(path *structpath.PathNode, value any, match func(*structpath.PathNode, any) bool) bool {
	switch v := value.(type) {
	case map[string]any:
		for key, val := range v {
			child := structpath.NewStringKey(path, key)
			if matchesKey(path, key, val, match) || setsField(child, val, match) {
				return true
			}
		}
	case []any:
		for i, elem := range v {
			if setsField(structpath.NewIndex(path, i), elem, match) {
				return true
			}
		}
	}
	return false
}

// matchesKey reports whether match returns true for val at key under path. A normalized value
// holds struct fields and map keys alike. The rules name a map key in bracket form, as
// properties['owner'], and NewStringKey only picks that form for a key that is not a valid field
// name, so the bracket form is matched too.
func matchesKey(path *structpath.PathNode, key string, val any, match func(*structpath.PathNode, any) bool) bool {
	return match(structpath.NewStringKey(path, key), val) || match(structpath.NewBracketString(path, key), val)
}

// isNestedPattern reports whether pattern names a field inside the value at path.
func isNestedPattern(path *structpath.PathNode, pattern *structpath.PatternNode) bool {
	return pattern.Len() > path.Len() && path.HasPatternPrefix(pattern.Prefix(path.Len()))
}

// nestedFieldFilter holds the lifecycle rules that name fields inside a whole-object change.
type nestedFieldFilter struct {
	ignored []*structpath.PatternNode
	// ignoredByResource holds the ignored fields the resource configs name, not defaults.yml.
	ignoredByResource []*structpath.PatternNode
	defaults          dresources.ResourceLifecycleConfig
	// configFields holds the paths of the fields the config sets in the object.
	configFields map[string]bool
}

func (f *nestedFieldFilter) dropFromConfig(path *structpath.PathNode, _ any) bool {
	return slices.ContainsFunc(f.ignored, path.HasPatternPrefix)
}

// keepsObject reports whether value is an object that only the ignored fields of defaults.yml
// empty. The API returns those, so the object itself, such as a continuous trigger that holds
// only pause_status, is still added or removed. An object of fields the API leaves out, such as
// an input-only telemetry_config, is not.
func (f *nestedFieldFilter) keepsObject(path *structpath.PathNode, value any) bool {
	return value != nil && stripFields(path, value, f.dropFromConfig) == nil &&
		stripFields(path, value, func(p *structpath.PathNode, _ any) bool {
			return slices.ContainsFunc(f.ignoredByResource, p.HasPatternPrefix)
		}) != nil
}

// dropFromRemote keeps a pinned default the config sets, so a config that sets it to another
// value, such as a schema's owner property set to alice, still reports the change.
func (f *nestedFieldFilter) dropFromRemote(path *structpath.PathNode, value any) bool {
	return f.dropFromConfig(path, value) || (!f.configFields[path.String()] && f.defaults.IsBackendDefault(path, value))
}

// addFieldPaths adds to paths the path of each field that value, the normalized value at path,
// holds, in both forms matchesKey tries for a map key.
func addFieldPaths(paths map[string]bool, path *structpath.PathNode, value any) {
	switch v := value.(type) {
	case map[string]any:
		for key, val := range v {
			child := structpath.NewStringKey(path, key)
			paths[child.String()] = true
			paths[structpath.NewBracketString(path, key).String()] = true
			addFieldPaths(paths, child, val)
		}
	case []any:
		for i, elem := range v {
			child := structpath.NewIndex(path, i)
			paths[child.String()] = true
			addFieldPaths(paths, child, elem)
		}
	}
}

// stripFields drops the fields of value, the normalized value at path, for which drop
// returns true. A map left empty only by dropping fields becomes nil.
func stripFields(path *structpath.PathNode, value any, drop func(*structpath.PathNode, any) bool) any {
	switch v := value.(type) {
	case map[string]any:
		result := make(map[string]any, len(v))
		for key, val := range v {
			child := structpath.NewStringKey(path, key)
			if matchesKey(path, key, val, drop) {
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
