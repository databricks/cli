package configsync

import (
	"errors"
	"fmt"
	"reflect"
	"slices"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/dynvar"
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
// a field like node_type_id may be what the user picked in the UI. In a list replaced as a
// whole, a field the config sets in an element keeps its config value when it is ignored, so
// the replace does not drop it. An object the config and the remote both hold never gets here
// (see convertPlanChange).
// authored is the config's value at fieldPath as the file writes it (see alignAuthored),
// or an invalid value when it is not known: a kept config value is written back as the file
// writes it, so a ${var.X} reference stays a reference. The paths of the kept values, relative
// to the change, are returned so reference restoration leaves them alone. A value the config sets
// inside a value the file writes as a reference cannot be kept, so such a change returns
// errInsideReference: writing it would replace the reference without the variable's values.
func applyLifecycle(resourceKey, fieldPath string, cd *deployplan.ChangeDesc, gitSource bool, authored dyn.Value) (*deployplan.ChangeDesc, []dyn.Path, error) {
	path, err := structpath.ParsePath(fieldPath)
	if err != nil {
		return nil, nil, err
	}
	resourceType := config.GetResourceTypeFromKey(resourceKey)
	backendDefault := cd.New == nil && cd.Remote != nil && !isJobRunAsPath(resourceKey+"."+fieldPath)
	remoteValue, err := normalizeValue(cd.Remote)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to normalize remote value: %w", err)
	}

	var f nestedFieldFilter
	for _, rc := range []*dresources.ResourceLifecycleConfig{
		dresources.GetResourceConfig(resourceType),
		dresources.GetGeneratedResourceConfig(resourceType),
		syncRules(resourceType, gitSource),
	} {
		for _, rule := range rc.IgnoreRemoteChanges {
			if path.HasPatternPrefix(rule.Field) {
				return nil, nil, nil
			}
			if isNestedPattern(path, rule.Field) {
				f.ignored = append(f.ignored, rule.Field)
			}
		}
		if backendDefault && remoteValue != nil && rc.IsBackendDefault(path, remoteValue) {
			return nil, nil, nil
		}
		for _, rule := range rc.BackendDefaults {
			if len(rule.Values) > 0 && isNestedPattern(path, rule.Field) {
				f.defaults.BackendDefaults = append(f.defaults.BackendDefaults, rule)
			}
		}
	}
	if len(f.ignored) == 0 && len(f.defaults.BackendDefaults) == 0 {
		return cd, nil, nil
	}

	newValue, err := normalizeValue(cd.New)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to normalize config value: %w", err)
	}
	remoteValue = f.syncValue(path, remoteValue, newValue, authored)
	if reflect.DeepEqual(stripFields(path, newValue, f.isIgnored), stripFields(path, remoteValue, f.isIgnored)) {
		return nil, nil, nil
	}
	if f.dropped {
		return nil, nil, errInsideReference
	}
	var kept []dyn.Path
	for _, c := range f.copied {
		c.parent[c.key] = asAuthored(c.parent[c.key], c.authored)
		kept = append(kept, relativePath(c.path, path.Len()))
	}

	synced := *cd
	synced.Remote = remoteValue
	return &synced, kept, nil
}

// isNestedPattern reports whether pattern names a field inside the value at path.
func isNestedPattern(path *structpath.PathNode, pattern *structpath.PatternNode) bool {
	return pattern.Len() > path.Len() && path.HasPatternPrefix(pattern.Prefix(path.Len()))
}

// nestedFieldFilter holds the lifecycle rules that name fields inside a whole-object change.
type nestedFieldFilter struct {
	ignored  []*structpath.PatternNode
	defaults dresources.ResourceLifecycleConfig
	// copied lists the config values syncValue kept. They stay resolved until the
	// comparison with the config is done.
	copied []copiedField
	// dropped reports a config value syncValue could not keep, as it is inside a reference.
	dropped bool
}

var errInsideReference = errors.New("the field is a variable reference")

// copiedField is a config value kept in parent[key] at path, and authored, the same value as
// the file writes it.
type copiedField struct {
	parent   map[string]any
	key      string
	path     *structpath.PathNode
	authored dyn.Value
}

// syncValue returns remote, the normalized remote value at path, as it is written back over
// config, the normalized config value there. An ignored field keeps the config's value, or is
// left out when the config does not set it. A backend default is left out unless the config
// sets the field, and one the config sets but the remote leaves out keeps the config's value.
// A map left empty only by dropping fields becomes nil. authored is config as the file writes it.
// Inside a value the file writes as a reference, nothing is kept: the config's values there are
// the variable's, which can be secrets.
func (f *nestedFieldFilter) syncValue(path *structpath.PathNode, remote, config any, authored dyn.Value) any {
	switch r := remote.(type) {
	case map[string]any:
		c, _ := config.(map[string]any)
		result := make(map[string]any, len(r))
		for key, val := range r {
			child := structpath.NewStringKey(path, key)
			configVal, configured := c[key]
			if f.isIgnored(child, val) {
				if configured {
					f.keepConfig(result, child, key, configVal, authored)
				}
				continue
			}
			if !configured && val != nil && f.defaults.IsBackendDefault(child, val) {
				continue
			}
			if s := f.syncValue(child, val, configVal, authoredChild(authored, authored.Get(key))); s != nil || val == nil {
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
				f.keepConfig(result, child, key, configVal, authored)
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
			var configElem any
			if pairs[i] >= 0 {
				configElem = c[pairs[i]]
			}
			result[i] = f.syncValue(structpath.NewIndex(path, i), elem, configElem, authoredChild(authored, authored.Index(pairs[i])))
		}
		return result
	}
	return remote
}

// keepConfig keeps configVal, the config's value of key at path, in result, and records
// authored's value of key, how the file writes it.
func (f *nestedFieldFilter) keepConfig(result map[string]any, path *structpath.PathNode, key string, configVal any, authored dyn.Value) {
	if isReference(authored) {
		f.dropped = true
		return
	}
	result[key] = configVal
	f.copied = append(f.copied, copiedField{parent: result, key: key, path: path, authored: authored.Get(key)})
}

// authoredChild returns child, a value inside authored, or authored itself when it is a
// reference, so the values below it are still known to be the variable's.
func authoredChild(authored, child dyn.Value) dyn.Value {
	if isReference(authored) {
		return authored
	}
	return child
}

func isReference(authored dyn.Value) bool {
	s, ok := authored.AsString()
	return ok && dynvar.ContainsVariableReference(s)
}

// asAuthored returns value, a config value, as the file writes it in authored: a kept string is
// taken from the file verbatim, so references and $${X} escapes survive.
func asAuthored(value any, authored dyn.Value) any {
	if s, ok := authored.AsString(); ok {
		if _, isString := value.(string); isString || dynvar.ContainsVariableReference(s) {
			return s
		}
	}
	switch v := value.(type) {
	case map[string]any:
		result := make(map[string]any, len(v))
		for key, val := range v {
			result[key] = asAuthored(val, authored.Get(key))
		}
		return result
	case []any:
		result := make([]any, len(v))
		for i, val := range v {
			result[i] = asAuthored(val, authored.Index(i))
		}
		return result
	}
	return value
}

// relativePath returns path below its first n components.
func relativePath(path *structpath.PathNode, n int) dyn.Path {
	var result dyn.Path
	for _, node := range path.AsSlice()[n:] {
		if key, ok := node.StringKey(); ok {
			result = append(result, dyn.Key(key))
		} else if i, ok := node.Index(); ok {
			result = append(result, dyn.Index(i))
		}
	}
	return result
}

// pairElements returns, for each remote element of the list at path, the index of the config
// element it stands for, or -1: one that matches it apart from ignored fields, else one with the
// same name. Pairing by index would move config values to another element once one is added or
// removed.
func (f *nestedFieldFilter) pairElements(path *structpath.PathNode, remote, config []any) []int {
	pairs := make([]int, len(remote))
	for i := range pairs {
		pairs[i] = -1
	}
	paired := make([]bool, len(config))
	match := func(same func(i, j int) bool) {
		for i := range remote {
			if pairs[i] >= 0 {
				continue
			}
			for j := range config {
				if !paired[j] && same(i, j) {
					pairs[i], paired[j] = j, true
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
