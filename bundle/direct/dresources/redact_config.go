package dresources

import (
	"reflect"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/convert"
	"github.com/databricks/cli/libs/structs/structaccess"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structwalk"
)

// RedactSensitiveConfigValues returns the bundle config as a dynamic value with
// the value of every field declared as sensitive_fields for its resource type
// replaced by "[redacted]". It also redacts every sensitive variable, since
// variables are the standard mechanism for supplying secret values and their
// resolved values must not appear in the output of `bundle validate -o json`.
// sensitiveVariables names the variables to redact.
func RedactSensitiveConfigValues(root *config.Root, sensitiveVariables map[string]bool) (dyn.Value, error) {
	fields := getSensitiveFields()

	for resourceType, fieldRules := range fields {
		resources, err := structaccess.GetByString(root, "resources."+resourceType)
		if err != nil {
			return dyn.InvalidValue, err
		}
		err = structwalk.Walk(resources, func(path *structpath.PathNode, val any, _ *reflect.StructField) {
			for _, fieldRule := range fieldRules {
				// The first segment of the path is the resource key, so we need to skip it and check the rest of the path
				rest := path.SkipPrefix(1)
				if rest.HasPatternPrefix(fieldRule.Field) {
					_ = structaccess.SetByString(root, "resources."+resourceType+path.String(), sensitiveRedactedMarker)
				}
			}
		})
		if err != nil {
			return dyn.InvalidValue, err
		}
	}

	v, err := convert.FromTyped(root, root.Value())
	if err != nil {
		return dyn.InvalidValue, err
	}
	return redactSensitiveVariables(v, sensitiveVariables)
}

const sensitiveRedactedMarker = "[redacted]"

// redactSensitiveVariables redacts the sensitive variables in v. The default is
// redacted too: it may reference another sensitive variable and has been resolved
// to the secret by the time the config is rendered. It works on the dynamic value
// because a default or value can be of any type (a complex variable holds a map or
// a list): replacing it with a string in the typed config makes the conversion fail
// with an error that quotes the secret.
func redactSensitiveVariables(v dyn.Value, sensitiveVariables map[string]bool) (dyn.Value, error) {
	for name := range sensitiveVariables {
		for _, field := range []string{"default", "value"} {
			p := dyn.NewPath(dyn.Key("variables"), dyn.Key(name), dyn.Key(field))
			old, err := dyn.GetByPath(v, p)
			if err != nil || old.Kind() == dyn.KindNil {
				continue
			}
			v, err = dyn.SetByPath(v, p, dyn.NewValue(sensitiveRedactedMarker, old.Locations()))
			if err != nil {
				return dyn.InvalidValue, err
			}
		}
	}
	return v, nil
}

// getSensitiveFields returns the map of resource type to list of sensitive fields.
func getSensitiveFields() map[string][]FieldRule {
	cfg := MustLoadConfig()
	fields := make(map[string][]FieldRule)
	for resourceType, rc := range cfg.Resources {
		if rc.SensitiveFields == nil {
			continue
		}
		fields[resourceType] = rc.SensitiveFields
	}
	return fields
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
