package config

import (
	"fmt"

	"github.com/databricks/cli/bundle/config/variable"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/dynvar"
	"github.com/databricks/cli/libs/dyn/merge"
)

// deferredOverride is a target override of a value that the base configuration
// sets to a complex variable, for example `tasks: ${var.job_tasks}`.
type deferredOverride struct {
	path     dyn.Path
	variable string
	override dyn.Value
}

// deferComplexVariableOverrides removes from target every map or sequence whose
// counterpart in base is a pure reference to a complex variable, and returns them.
// They cannot be merged into the reference string; [mergeDeferredOverrides] merges
// them into the variable's value instead. Returns target itself when nothing is deferred.
func deferComplexVariableOverrides(variables, base, target dyn.Value, path dyn.Path) (dyn.Value, []deferredOverride) {
	bm, ok := base.AsMap()
	if !ok {
		return target, nil
	}
	tm, ok := target.AsMap()
	if !ok {
		return target, nil
	}

	var deferred []deferredOverride
	out := dyn.NewMapping()
	for _, pair := range tm.Pairs() {
		key := pair.Key.MustString()
		override := pair.Value
		keyPath := path.Append(dyn.Key(key))
		baseValue, _ := bm.GetByString(key)

		if name, ok := complexVariableReference(variables, baseValue); ok {
			if k := override.Kind(); k == dyn.KindMap || k == dyn.KindSequence {
				deferred = append(deferred, deferredOverride{path: keyPath, variable: name, override: override})
				continue
			}
		}

		override, nested := deferComplexVariableOverrides(variables, baseValue, override, keyPath)
		deferred = append(deferred, nested...)
		out.SetLoc(key, pair.Key.Locations(), override)
	}
	if len(deferred) == 0 {
		return target, nil
	}
	return dyn.NewValue(out, target.Locations()), deferred
}

// complexVariableReference returns the variable name if v is exactly ${var.<name>}
// or ${variables.<name>.value} and that variable is of complex type.
func complexVariableReference(variables, v dyn.Value) (string, bool) {
	s, ok := v.AsString()
	if !ok {
		return "", false
	}
	p, ok := dynvar.PureReferenceToPath(s)
	if !ok {
		return "", false
	}
	isWholeValue := (len(p) == 2 && p[0].Key() == "var") ||
		(len(p) == 3 && p[0].Key() == "variables" && p[2].Key() == "value")
	if !isWholeValue {
		return "", false
	}
	name := p[1].Key()
	typ, ok := variables.Get(name).Get("type").AsString()
	if !ok || typ != string(variable.VariableTypeComplex) {
		return "", false
	}
	return name, true
}

// mergeDeferredOverrides replaces each deferred variable reference in root with the
// variable's value merged with the target override, so the override merges the same
// way as an override of a value written inline. root must have the target's
// variable overrides applied. variableFile returns the target's variable overrides
// file (see mutator.VariableOverridesPath), or an invalid value if there is none.
func mergeDeferredOverrides(root dyn.Value, deferred []deferredOverride, variableFile func() (dyn.Value, error)) (dyn.Value, error) {
	for _, d := range deferred {
		ref, err := dyn.GetByPath(root, d.path)
		if err != nil {
			return dyn.InvalidValue, err
		}
		value, err := complexVariableValue(root.Get("variables").Get(d.variable), d.variable, variableFile)
		if err != nil {
			return dyn.InvalidValue, fmt.Errorf("failed to merge target override into %s: %w", d.path, err)
		}
		// Variable resolution gives a resolved pure reference the location of the reference.
		merged, err := merge.Merge(dyn.NewValue(value.Value(), ref.Locations()), d.override)
		if err != nil {
			return dyn.InvalidValue, fmt.Errorf("failed to merge target override into %s (set to ${var.%s}): %w", d.path, d.variable, err)
		}
		root, err = dyn.SetByPath(root, d.path, merged)
		if err != nil {
			return dyn.InvalidValue, err
		}
	}
	return root, nil
}

// complexVariableValue returns the value SetVariables assigns to a complex variable:
// its value if already set, then the variables file, then its default. Environment
// variables cannot set complex variables, so they are not consulted.
func complexVariableValue(v dyn.Value, name string, variableFile func() (dyn.Value, error)) (dyn.Value, error) {
	value := v.Get("value")
	if !value.IsValid() || value.Kind() == dyn.KindNil {
		if l := v.Get("lookup"); l.IsValid() && l.Kind() != dyn.KindNil {
			return dyn.InvalidValue, fmt.Errorf("variable %s is defined with a lookup", name)
		}
		file, err := variableFile()
		if err != nil {
			return dyn.InvalidValue, err
		}
		value = file.Get(name)
		if !value.IsValid() || value.Kind() == dyn.KindNil {
			value = v.Get("default")
		}
	}
	if k := value.Kind(); k != dyn.KindMap && k != dyn.KindSequence {
		return dyn.InvalidValue, fmt.Errorf("variable %s does not have a map or sequence value", name)
	}
	return value, nil
}
