package direct

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/dynvar"
	"github.com/databricks/cli/libs/structs/structaccess"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structvar"
)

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

// isSensitiveField reports whether the adapter marks the field, given as a path string, as sensitive.
func isSensitiveField(adapter *dresources.Adapter, field string) bool {
	path, err := structpath.ParsePath(field)
	return err == nil && isSensitivePath(adapter.ResourceConfig().SensitiveFields, path)
}

// redactSensitiveFields replaces (or zeros) scalar fields in s (a pointer to a typed struct)
// that the adapter marks as sensitive. replacement is what to set the field to; pass
// deployplan.RedactedValue for plan output display, or "" for state-file storage.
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
	return redactSensitiveFields(adapter, s, deployplan.RedactedValue)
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
				ch.Old = deployplan.RedactedValue
			}
			if v, ok := ch.New.(string); ok && v != "" {
				ch.New = deployplan.RedactedValue
			}
			if v, ok := ch.Remote.(string); ok && v != "" {
				ch.Remote = deployplan.RedactedValue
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

// redactPlanEntry redacts new_state, remote_state and changes of a plan entry, and the templates of its
// credentials' remote value references. It runs once planning is done: the plan must not be serialized
// before this, and apply reads the unredacted cache, not new_state, so nothing after this point
// re-serializes the values into the entry.
func redactPlanEntry(adapter *dresources.Adapter, entry *deployplan.PlanEntry) error {
	// A credential's template is its configured text (a secret value set from a variable that embeds a
	// reference). Without it every deployed value fits.
	for i := range entry.RemoteValueRefs {
		field := entry.RemoteValueRefs[i].Field
		if isSensitiveField(adapter, field) || deployplan.IsPlaintextCredential(field) {
			entry.RemoteValueRefs[i].Template = ""
		}
	}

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
// The values come from buildPlannedState, as makePlan builds them, so apply sends what a plain deploy
// sends. Only a value the configuration sets is restored: a field that still holds a reference after
// initialize cannot be resolved without deploying the other resources or running the build, so it is
// refused and only a plain deploy sends it. A reference to a resource the config no longer has is
// reported as such, since a new plan is what the config change needs.
func restoreSensitiveFields(adapter *dresources.Adapter, resourceKey string, planned *structvar.StructVar, root *config.Root) error {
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

	var errs []error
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
			delete(planned.Refs, path.String())
			continue
		}
		if err := structaccess.Set(planned.Value, path, value); err != nil {
			return fmt.Errorf("resource %s: restoring sensitive field %s: %w", resourceKey, path, err)
		}

		key := path.String()
		ref, ok := state.Refs[key]
		if !ok {
			delete(planned.Refs, key)
			continue
		}
		if err := checkSensitiveRefTargets(root, resourceKey, path, ref); err != nil {
			return err
		}
		// Only the references are named: the rest of the field's text can be part of the secret.
		errs = append(errs, fmt.Errorf("resource %s: sensitive field %s references %s, which deploy --plan cannot resolve; run 'bundle deploy' without --plan", resourceKey, path, referencesOf(ref)))
	}
	return errors.Join(errs...)
}

// checkSensitiveRefTargets reports a resource the reference of a sensitive field points to that is no
// longer in the config. Such a reference is refused anyway, but the missing resource is what a new
// plan addresses, so it is the error to act on.
func checkSensitiveRefTargets(root *config.Root, resourceKey string, path *structpath.PathNode, ref string) error {
	r, ok := dynvar.NewRef(dyn.V(ref))
	if !ok {
		return nil
	}
	for _, target := range r.References() {
		p, err := dyn.NewPathFromString(target)
		if err != nil {
			continue
		}
		node, _ := config.GetNodeAndType(p)
		if node == nil {
			continue
		}
		nodeKey := node.String()
		targetConfig, err := root.GetResourceConfig(nodeKey)
		if err != nil {
			return fmt.Errorf("resource %s: %w", resourceKey, err)
		}
		if targetConfig == nil {
			return fmt.Errorf("%s is not in the config; run 'bundle plan' again", nodeKey)
		}
	}
	return nil
}

// refsForDisplay returns a copy of refs in which a sensitive field shows only its references: the rest of its
// text can be part of the secret.
func refsForDisplay(adapter *dresources.Adapter, refs map[string]string) map[string]string {
	out := maps.Clone(refs)
	for key, template := range refs {
		if isSensitiveField(adapter, key) {
			out[key] = referencesOf(template)
		}
	}
	return out
}

// referencesOf returns the references in template, each as "${...}", separated by commas.
func referencesOf(template string) string {
	r, ok := dynvar.NewRef(dyn.V(template))
	if !ok {
		return ""
	}
	var refs []string
	for _, path := range r.References() {
		refs = append(refs, "${"+path+"}")
	}
	return strings.Join(refs, ", ")
}

// isZeroValue reports whether a field of a saved plan's state holds no value.
func isZeroValue(v any) bool {
	return v == nil || v == ""
}
