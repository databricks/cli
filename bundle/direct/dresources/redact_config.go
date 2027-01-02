package dresources

import (
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/convert"
	"github.com/databricks/cli/libs/structs/structpath"
)

// RedactSensitiveConfigValues returns the bundle config as a dynamic value in which
// every field declared as sensitive_fields for its resource type, and the default and
// value of every variable in sensitiveVariables, are replaced with "[redacted]".
// Variables are the standard mechanism for supplying secret values, so their resolved
// values must not appear in the output of `bundle validate -o json`.
//
// It redacts the dynamic value and leaves root as it is. A variable's default or value
// can be of any type (a complex variable holds a map or a list), and replacing it with
// a string in the typed config would make convert.FromTyped fail against the map, list
// or number in the dynamic value.
func RedactSensitiveConfigValues(root *config.Root, sensitiveVariables map[string]bool) (dyn.Value, error) {
	v, err := convert.FromTyped(root, root.Value())
	if err != nil {
		return dyn.InvalidValue, err
	}
	return dyn.Walk(v, func(p dyn.Path, v dyn.Value) (dyn.Value, error) {
		if len(p) == 0 {
			return v, nil
		}
		switch p[0].Key() {
		case "resources":
			// Skip resource types without sensitive fields.
			if len(p) == 2 && len(GetResourceConfig(p[1].Key()).SensitiveFields) == 0 {
				return v, dyn.ErrSkip
			}
			if IsSensitiveResourceField(p) {
				return redacted(v), dyn.ErrSkip
			}
			return v, nil
		case "variables":
			if len(p) == 3 && sensitiveVariables[p[1].Key()] && (p[2].Key() == "default" || p[2].Key() == "value") {
				return redacted(v), dyn.ErrSkip
			}
			if len(p) >= 3 {
				return v, dyn.ErrSkip
			}
			return v, nil
		default:
			return v, dyn.ErrSkip
		}
	})
}

const sensitiveRedactedMarker = "[redacted]"

func redacted(v dyn.Value) dyn.Value {
	if v.Kind() == dyn.KindNil {
		return v
	}
	return dyn.NewValue(sensitiveRedactedMarker, v.Locations())
}

// IsSensitiveResourceField reports whether p is a field under resources.<type>.<key>
// that the resource type declares as sensitive.
func IsSensitiveResourceField(p dyn.Path) bool {
	if len(p) < 4 || p[0].Key() != "resources" {
		return false
	}
	field, err := structpath.ParsePath(p[3:].String())
	if err != nil {
		return false
	}
	for _, rule := range GetResourceConfig(p[1].Key()).SensitiveFields {
		if field.HasPatternPrefix(rule.Field) {
			return true
		}
	}
	return false
}

// RefersToSensitiveResourceField reports whether the reference target p names a sensitive
// field, a field inside one, a parent of one, or a resource that has one: resolving any of
// these copies a value the resource type keeps out of plain text.
func RefersToSensitiveResourceField(p dyn.Path) bool {
	if len(p) < 3 || p[0].Key() != "resources" {
		return false
	}
	rules := GetResourceConfig(p[1].Key()).SensitiveFields
	if len(rules) == 0 {
		return false
	}
	if len(p) == 3 {
		// The whole resource holds every sensitive field of its type.
		return true
	}
	field, err := structpath.ParsePath(p[3:].String())
	if err != nil {
		return false
	}
	return TouchesSensitiveField(rules, field)
}
