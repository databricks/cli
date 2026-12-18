package config

import (
	"errors"
	"fmt"
	"slices"

	"github.com/databricks/cli/bundle/config/variable"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/convert"
	"github.com/databricks/cli/libs/dyn/dynvar"
)

// VariableValueFunc returns the value a variable gets, given its name and its
// definition in the configuration, the way SetVariables assigns it. It returns
// [ErrSensitiveVariable] for a sensitive variable: inlining its value would hide the
// reference from the check that it is only used in sensitive fields. It returns
// [ErrSensitivityUnknown] when that cannot be known yet.
type VariableValueFunc func(name string, definition dyn.Value) (dyn.Value, error)

// ErrSensitiveVariable is returned by a [VariableValueFunc] for a sensitive variable.
var ErrSensitiveVariable = errors.New("sensitive variable")

// ErrSensitivityUnknown is returned by a [VariableValueFunc] when the bundle may run
// Python code, which can define a secret that makes the variable sensitive after target
// selection, once the value would already be in the configuration.
var ErrSensitivityUnknown = errors.New("sensitivity unknown")

// inlineOverriddenComplexVariables replaces, in root, each pure reference to a complex
// variable that target overrides with a map or a sequence by the variable's value.
// Targets are merged before variables are resolved, so the override would otherwise be
// merged into the reference string; this way it merges the same way as into a value
// written inline. Other uses of the variable keep the reference.
func inlineOverriddenComplexVariables(root, target dyn.Value, fields []string, variableValue VariableValueFunc) (dyn.Value, diag.Diagnostics, error) {
	var diags diag.Diagnostics
	for _, f := range fields {
		path := dyn.NewPath(dyn.Key(f))
		base, changed, err := inlineAt(root.Get("variables"), root.Get(f), target.Get(f), path, variableValue, &diags)
		if err != nil {
			return dyn.InvalidValue, diags, err
		}
		if !changed {
			continue
		}
		root, err = dyn.SetByPath(root, path, base)
		if err != nil {
			return dyn.InvalidValue, diags, err
		}
	}
	return root, diags, nil
}

// inlineAt returns base with the overridden references inlined, and whether it changed.
// It appends the warnings from normalizing the inlined values to diags.
func inlineAt(variables, base, target dyn.Value, path dyn.Path, variableValue VariableValueFunc, diags *diag.Diagnostics) (dyn.Value, bool, error) {
	if k := target.Kind(); k != dyn.KindMap && k != dyn.KindSequence {
		return base, false, nil
	}

	if ref, ok := base.AsString(); ok {
		name, ok := complexVariableReference(variables, ref)
		if !ok {
			return base, false, nil
		}
		value, err := complexVariableValue(variables.Get(name), name, ref, variableValue)
		if err == nil && value.Kind() != target.Kind() {
			err = fmt.Errorf("it is set to %s, whose value is a %s, and the target sets a %s", ref, value.Kind(), target.Kind())
		}
		if err != nil {
			return dyn.InvalidValue, false, fmt.Errorf("cannot merge the target override into %s: %w", path, err)
		}
		// Variable resolution gives a resolved pure reference the location of the reference.
		value = dyn.NewValue(value.Value(), base.Locations())

		// The target override is normalized to the field's type; a variable's value is not.
		value, err = normalizeAt(value, path, diags)
		if err != nil {
			return dyn.InvalidValue, false, err
		}

		// The value can itself refer to complex variables the target overrides.
		value, _, err = inlineAt(variables, value, target, path, variableValue, diags)
		return value, true, err
	}

	// Sequences concatenate when merged, so only maps are descended into.
	bm, ok := base.AsMap()
	if !ok {
		return base, false, nil
	}
	tm, ok := target.AsMap()
	if !ok {
		return base, false, nil
	}
	var out *dyn.Mapping
	for _, pair := range tm.Pairs() {
		key := pair.Key.MustString()
		child, found := bm.GetPairByString(key)
		if !found {
			continue
		}
		v, changed, err := inlineAt(variables, child.Value, pair.Value, path.Append(dyn.Key(key)), variableValue, diags)
		if err != nil {
			return dyn.InvalidValue, false, err
		}
		if changed {
			if out == nil {
				clone := bm.Clone()
				out = &clone
			}
			out.SetLoc(key, child.Key.Locations(), v)
		}
	}
	if out == nil {
		return base, false, nil
	}
	return dyn.NewValue(*out, base.Locations()), true, nil
}

// normalizeAt normalizes v to the type of the field at path in [Root], and appends the
// warnings to diags. They leave values out: the variable may be sensitive.
func normalizeAt(v dyn.Value, path dyn.Path, diags *diag.Diagnostics) (dyn.Value, error) {
	wrapped := v
	for _, c := range slices.Backward(path) {
		wrapped = dyn.V(map[string]dyn.Value{c.Key(): wrapped})
	}
	normalized, normalizeDiags := convert.Normalize(Root{}, wrapped, convert.OmitValues)
	*diags = diags.Extend(normalizeDiags)
	return dyn.GetByPath(normalized, path)
}

// complexVariableReference returns the variable name if ref is exactly ${var.<name>}
// or ${variables.<name>.value} and that variable is of complex type.
func complexVariableReference(variables dyn.Value, ref string) (string, bool) {
	p, ok := dynvar.PureReferenceToPath(ref)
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

// complexVariableValue returns the map or sequence value of the complex variable
// that ref refers to.
func complexVariableValue(definition dyn.Value, name, ref string, variableValue VariableValueFunc) (dyn.Value, error) {
	value, err := variableValue(name, definition)
	if errors.Is(err, ErrSensitiveVariable) {
		return dyn.InvalidValue, fmt.Errorf("it is set to %s, a sensitive variable", ref)
	}
	if errors.Is(err, ErrSensitivityUnknown) {
		return dyn.InvalidValue, fmt.Errorf("it is set to %s, and the bundle may run Python code, which can make that variable sensitive; set targets.<target>.variables.%s.default to replace the whole value instead", ref, name)
	}
	if err != nil {
		return dyn.InvalidValue, err
	}
	switch value.Kind() {
	case dyn.KindMap, dyn.KindSequence:
		return value, nil
	case dyn.KindInvalid, dyn.KindNil:
		return dyn.InvalidValue, fmt.Errorf("it is set to %s, which is defined with a lookup", ref)
	default:
		// A reference is configuration, not a value, so it is shown.
		if s, ok := value.AsString(); ok && dynvar.ContainsVariableReference(s) {
			return dyn.InvalidValue, fmt.Errorf("it is set to %s, which is defined as %s; set targets.<target>.variables.%s.default to replace the whole value instead", ref, s, name)
		}
		return dyn.InvalidValue, fmt.Errorf("it is set to %s, whose value is not a map or a sequence; set targets.<target>.variables.%s.default to replace the whole value instead", ref, name)
	}
}
