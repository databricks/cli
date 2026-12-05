package direct

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/dynvar"
	"github.com/databricks/cli/libs/structs/structaccess"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structvar"
)

const sensitiveRedactedValue = "[redacted]"

// sensitivePaths parses the sensitive field rules of a resource type.
func sensitivePaths(rules []dresources.FieldRule) ([]*structpath.PathNode, error) {
	var paths []*structpath.PathNode
	for _, rule := range rules {
		field := rule.Field.String()
		path, err := structpath.ParsePath(field)
		if err != nil {
			return nil, fmt.Errorf("parsing sensitive field path %q: %w", field, err)
		}
		paths = append(paths, path)
	}
	return paths, nil
}

// isSensitivePath reports whether path is a field, or inside a field, that the rules mark as sensitive.
func isSensitivePath(rules []dresources.FieldRule, path *structpath.PathNode) bool {
	for _, rule := range rules {
		if path.HasPatternPrefix(rule.Field) {
			return true
		}
	}
	return false
}

// touchesSensitivePath reports whether path is a sensitive field, inside one, or holds one. A remote state
// read from a saved plan redacts the sensitive fields, so a value that holds one must not come from it.
func touchesSensitivePath(rules []dresources.FieldRule, path *structpath.PathNode) bool {
	for _, rule := range rules {
		if matchesFieldRuleBidirectional(path, rule.Field) {
			return true
		}
	}
	return false
}

// holdsSensitiveRef reports whether a restored state has a reference in a sensitive field.
func holdsSensitiveRef(adapter *dresources.Adapter, sv *structvar.StructVar) (bool, error) {
	for key := range sv.Refs {
		path, err := structpath.ParsePath(key)
		if err != nil {
			return false, fmt.Errorf("parsing reference path %q: %w", key, err)
		}
		if isSensitivePath(adapter.ResourceConfig().SensitiveFields, path) {
			return true, nil
		}
	}
	return false, nil
}

// sensitiveBuildOutput returns a sensitive field of sv that references a build output, with the field path and
// the reference. deploy --plan does not run the build, so such a reference cannot be resolved before the uploads.
func sensitiveBuildOutput(adapter *dresources.Adapter, sv *structvar.StructVar) (string, string, bool) {
	for _, key := range slices.Sorted(maps.Keys(sv.Refs)) {
		path, err := structpath.ParsePath(key)
		if err != nil || !isSensitivePath(adapter.ResourceConfig().SensitiveFields, path) {
			continue
		}
		refs, ok := dynvar.NewRef(dyn.V(sv.Refs[key]))
		if !ok {
			continue
		}
		for _, target := range refs.References() {
			if isBuildOutput(target) {
				return key, "${" + target + "}", true
			}
		}
	}
	return "", "", false
}

// redactSensitiveFields replaces (or zeros) scalar fields in s (a pointer to a typed struct)
// that the adapter marks as sensitive. replacement is what to set the field to; pass
// sensitiveRedactedValue for plan output display, or "" for state-file storage.
func redactSensitiveFields(adapter *dresources.Adapter, s any, replacement string) error {
	if s == nil {
		return nil
	}

	paths, err := sensitivePaths(adapter.ResourceConfig().SensitiveFields)
	if err != nil {
		return err
	}
	for _, path := range paths {
		fv, err := structaccess.Get(s, path)
		if err != nil {
			continue
		}
		if fv == nil {
			// structaccess.Get returns nil for omitempty fields whose value is zero.
			// Such fields are absent from JSON, so there is nothing to redact or zero.
			continue
		}
		_ = structaccess.Set(s, path, replacement)
	}

	return nil
}

// redactStruct replaces sensitive fields with "[redacted]" for display in plan output.
func redactStruct(adapter *dresources.Adapter, s any) error {
	return redactSensitiveFields(adapter, s, sensitiveRedactedValue)
}

// zeroSensitiveFields clears sensitive fields to their zero value for safe storage in
// the state file. This avoids a false "local change" diff on the next plan (the state
// stores "" instead of the actual value, so old==new==nil/zero and drift detection
// falls back to remote comparison via RemoteAlreadySet).
func zeroSensitiveFields(adapter *dresources.Adapter, s any) error {
	return redactSensitiveFields(adapter, s, "")
}

// redactChanges replaces the Old, New, and Remote values in any ChangeDesc whose
// path is marked sensitive by the adapter, so the plan output does not leak them.
// Empty/nil values are left as-is (they carry no secret).
func redactChanges(adapter *dresources.Adapter, changes deployplan.Changes) error {
	fields := adapter.GetSensitiveFields()
	for pathString, ch := range changes {
		if slices.Contains(fields, pathString) {
			if v, ok := ch.Old.(string); ok && v != "" {
				ch.Old = sensitiveRedactedValue
			}
			if v, ok := ch.New.(string); ok && v != "" {
				ch.New = sensitiveRedactedValue
			}
			if v, ok := ch.Remote.(string); ok && v != "" {
				ch.Remote = sensitiveRedactedValue
			}
		}
	}
	return nil
}

// withoutSensitiveRefs returns a copy of refs without the references of sensitive fields. The map is
// shared with the state cache that a plain deploy applies, so it is not changed. A reference left in a
// sensitive field would show its template in the plan, and apply takes that value from the config.
func withoutSensitiveRefs(rules []dresources.FieldRule, refs map[string]string) (map[string]string, error) {
	if refs == nil {
		return nil, nil
	}
	out := maps.Clone(refs)
	for key := range refs {
		path, err := structpath.ParsePath(key)
		if err != nil {
			return nil, fmt.Errorf("parsing reference path %q: %w", key, err)
		}
		if isSensitivePath(rules, path) {
			delete(out, key)
		}
	}
	return out, nil
}

// redactPlanEntry redacts new_state, remote_state and changes of a plan entry. It runs once planning
// is done: the plan must not be serialized before this, and apply reads the unredacted cache, not
// new_state, so nothing after this point re-serializes the values into the entry.
func redactPlanEntry(adapter *dresources.Adapter, entry *deployplan.PlanEntry) error {
	if len(adapter.GetSensitiveFields()) == 0 {
		return nil
	}

	if entry.NewState != nil {
		sv, err := entry.NewState.ToStructVar(adapter.StateType())
		if err != nil {
			return fmt.Errorf("redacting new_state: %w", err)
		}
		if err := redactStruct(adapter, sv.Value); err != nil {
			return fmt.Errorf("redacting new_state: %w", err)
		}
		redacted, err := sv.ToJSON()
		if err != nil {
			return fmt.Errorf("redacting new_state: %w", err)
		}
		redacted.Refs, err = withoutSensitiveRefs(adapter.ResourceConfig().SensitiveFields, redacted.Refs)
		if err != nil {
			return fmt.Errorf("redacting new_state: %w", err)
		}
		*entry.NewState = *redacted
	}

	if entry.RemoteState != nil {
		if err := redactStruct(adapter, entry.RemoteState); err != nil {
			return fmt.Errorf("redacting remote_state: %w", err)
		}
	}

	if entry.Changes != nil {
		if err := redactChanges(adapter, entry.Changes); err != nil {
			return fmt.Errorf("redacting changes: %w", err)
		}
	}

	return nil
}

// restoreSensitiveFields restores the sensitive fields of a saved plan's state, planned, from the config.
// The values and their references come from buildPlannedState, as makePlan builds them. A reference
// to a resource the plan does not depend on is an error, since apply would not order the resource
// before this one. The references are resolved before deploy by resolvePlanRefs, as planning does.
func restoreSensitiveFields(adapter *dresources.Adapter, resourceKey string, dependsOn []deployplan.DependsOnEntry, planned *structvar.StructVar, root *config.Root) error {
	rules := dresources.GetResourceConfig(config.GetResourceTypeFromKey(resourceKey)).SensitiveFields
	if len(rules) == 0 {
		return nil
	}
	paths, err := sensitivePaths(rules)
	if err != nil {
		return err
	}

	// Each resource is looked up once, so a missing one is reported once rather than once per field.
	inputConfig, err := root.GetResourceConfig(resourceKey)
	if err != nil {
		return err
	}
	if inputConfig == nil {
		for _, path := range paths {
			if v, err := structaccess.Get(planned.Value, path); err == nil && !isZeroValue(v) {
				return fmt.Errorf("resource %s is not in the config; run 'bundle plan' again", resourceKey)
			}
		}
		return nil
	}

	state, err := buildPlannedState(adapter, resourceKey, inputConfig, root)
	if err != nil {
		return fmt.Errorf("resource %s: %w", resourceKey, err)
	}

	for _, path := range paths {
		plannedValue, err := structaccess.Get(planned.Value, path)
		if err != nil {
			continue
		}
		v, err := structaccess.Get(state.Value, path)
		if err != nil {
			continue
		}
		value, _ := v.(string)
		if value == "" {
			if !isZeroValue(plannedValue) {
				return fmt.Errorf("resource %s: the config has no value for sensitive field %s; set the variable it uses with --var or BUNDLE_VAR_<name>", resourceKey, path)
			}
		} else if err := structaccess.Set(planned.Value, path, value); err != nil {
			return fmt.Errorf("resource %s: restoring sensitive field %s: %w", resourceKey, path, err)
		}

		key := path.String()
		ref, ok := state.Refs[key]
		if !ok {
			delete(planned.Refs, key)
			continue
		}
		if target, ok := unplannedReference(dependsOn, ref); ok {
			return fmt.Errorf("resource %s: sensitive field %s now references %s, which the saved plan does not depend on; run 'bundle plan' again", resourceKey, path, target)
		}
		if planned.Refs == nil {
			planned.Refs = make(map[string]string)
		}
		planned.Refs[key] = ref
	}
	return nil
}

// unplannedReference returns a resource that ref refers to and dependsOn does not list, if there is one.
func unplannedReference(dependsOn []deployplan.DependsOnEntry, ref string) (string, bool) {
	r, ok := dynvar.NewRef(dyn.V(ref))
	if !ok {
		return "", false
	}
	for _, target := range r.References() {
		// A build output is not a resource, so the plan has no dependency for it. restoreSavedPlanStates
		// refuses one in a sensitive field before this check.
		if isBuildOutput(target) {
			continue
		}
		p, err := dyn.NewPathFromString(target)
		if err != nil {
			return target, true
		}
		node, _ := config.GetNodeAndType(p)
		if node == nil {
			return target, true
		}
		nodeKey := node.String()
		if !slices.ContainsFunc(dependsOn, func(d deployplan.DependsOnEntry) bool { return d.Node == nodeKey }) {
			return nodeKey, true
		}
	}
	return "", false
}

// referenceLookup returns the value a reference resolves to before deploy, or errDelayed when the value
// is only known after the target is deployed.
type referenceLookup func(context.Context, *structpath.PathNode) (any, error)

// isZeroValue reports whether a field of a saved plan's state holds no value.
func isZeroValue(v any) bool {
	return v == nil || v == ""
}
