package config

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/databricks/cli/bundle/config/variable"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structvar"
)

// VariableValueFunc returns the value a variable gets, given its name and its
// definition in the configuration, the way SetVariables assigns it. It returns
// [ErrSensitiveVariable] for a sensitive variable: inlining its value would hide the
// reference from the check that it is only used in sensitive fields. It returns
// [ErrSensitivityUnknown] when that cannot be known yet.
type VariableValueFunc func(name string, definition structvar.View) (structvar.View, error)

// ErrSensitiveVariable is returned by a [VariableValueFunc] for a sensitive variable.
var ErrSensitiveVariable = errors.New("sensitive variable")

// ErrSensitivityUnknown is returned by a [VariableValueFunc] when the bundle may run
// Python code, which can define a secret that makes the variable sensitive after target
// selection, once the value would already be in the configuration.
var ErrSensitivityUnknown = errors.New("sensitivity unknown")

// inlinedVariable is a pure reference to a complex variable at path, and the variable's
// value that replaces it, converted to the type of the field at path.
type inlinedVariable struct {
	path  *structpath.PathNode
	value structvar.View

	// ref is the reference the value replaces; inRefs is whether it is held as a
	// reference (in a field that cannot hold a string) rather than as a string.
	ref    string
	inRefs bool
	locs   []diag.Location
}

// inlinedReference is a reference that [Root.MergeTargetOverrides] replaced with a
// complex variable's value.
type inlinedReference struct {
	path   *structpath.PathNode
	ref    string
	inRefs bool
	locs   []diag.Location
}

// RestoreInlinedReferences puts back the variable references that the last
// [Root.MergeTargetOverrides] replaced with the variable's value to merge a target override
// into it (for example tasks: ${var.job_tasks}), with the target override merged into it.
func (r *Root) RestoreInlinedReferences() error {
	for _, in := range slices.Backward(r.inlinedReferences) {
		if err := r.Delete(in.path); err != nil {
			return err
		}
		var err error
		if in.inRefs {
			err = r.SetReference(in.path, in.ref)
		} else {
			err = r.Set(in.path, in.ref)
		}
		if err != nil {
			return err
		}
		r.SetLocations(in.path, in.locs)
	}
	r.inlinedReferences = nil
	return nil
}

// complexVariableInliner finds the pure references to complex variables that a target
// overrides with a map or a sequence. Targets are merged before variables are resolved,
// so the override would otherwise be merged into the reference string; replacing it by
// the variable's value makes it merge the same way as into a value written inline. Other
// uses of the variable keep the reference.
type complexVariableInliner struct {
	root *Root

	// variables are the variable definitions with the target's variable overrides.
	variables     structvar.View
	variableValue VariableValueFunc
	diags         diag.Diagnostics
}

// inline returns the references in fields of the root configuration that target
// overrides, with their values. It doesn't change the configuration.
func (c *complexVariableInliner) inline(target structvar.View, fields []string) ([]inlinedVariable, error) {
	var out []inlinedVariable
	for _, f := range fields {
		inlined, err := c.inlineAt(c.root, c.root.View().Get(f), target.Get(f), structpath.NewStringKey(nil, f))
		if err != nil {
			return nil, err
		}
		out = append(out, inlined...)
	}
	return out, nil
}

// inlineAt returns the overridden references at or below path in base, the view of the
// value at path in r.
func (c *complexVariableInliner) inlineAt(r *Root, base, target structvar.View, path *structpath.PathNode) ([]inlinedVariable, error) {
	if k := target.Kind(); k != structvar.KindMap && k != structvar.KindSequence {
		return nil, nil
	}

	if ref, inRefs, ok := referenceAt(r, base, path); ok {
		name, ok := complexVariableReference(c.variables, ref)
		if !ok {
			return nil, nil
		}
		value, err := complexVariableValue(c.variables.Get(name), name, ref, c.variableValue)
		if err == nil && value.Kind() != target.Kind() {
			err = fmt.Errorf("it is set to %s, whose value is a %s, and the target sets a %s", ref, value.Kind(), target.Kind())
		}
		if err != nil {
			return nil, fmt.Errorf("cannot merge the target override into %s: %w", path, err)
		}
		// Variable resolution gives a resolved pure reference the location of the reference.
		locs := r.GetLocationsOfExact(path)
		value = value.WithLocations(locs)

		// The value is converted to the field's type, as the target override is. The
		// diagnostics leave the value out: the variable may be sensitive.
		var scratch Root
		if err := c.assign(&scratch, path, value); err != nil {
			return nil, err
		}

		// The value can itself refer to complex variables the target overrides.
		nested, err := c.inlineAt(&scratch, scratch.View().Lookup(path), target, path)
		if err != nil {
			return nil, err
		}
		for _, n := range nested {
			if err := c.assign(&scratch, n.path, n.value); err != nil {
				return nil, err
			}
		}
		return []inlinedVariable{{path: path, value: scratch.View().Lookup(path), ref: ref, inRefs: inRefs, locs: locs}}, nil
	}

	// Sequences concatenate when merged, so only maps are descended into.
	if base.Kind() != structvar.KindMap || target.Kind() != structvar.KindMap {
		return nil, nil
	}
	targetItems := map[string]structvar.View{}
	for k, v := range target.MapItems() {
		targetItems[k] = v
	}
	var out []inlinedVariable
	for _, k := range slices.Sorted(maps.Keys(targetItems)) {
		child := base.Get(k)
		if !child.IsValid() {
			continue
		}
		inlined, err := c.inlineAt(r, child, targetItems[k], structpath.NewStringKey(path, k))
		if err != nil {
			return nil, err
		}
		out = append(out, inlined...)
	}
	return out, nil
}

// assign sets value at path in r, and keeps the diagnostics, which leave the value out.
func (c *complexVariableInliner) assign(r *Root, path *structpath.PathNode, value structvar.View) error {
	diags, err := r.assignWithoutValues(path, value)
	c.diags = c.diags.Extend(diags)
	return err
}

// assignWithoutValues is [Root.Decode] whose diagnostics leave the values out.
func (r *Root) assignWithoutValues(path *structpath.PathNode, v structvar.View) (diag.Diagnostics, error) {
	sv := r.vars()
	defer r.store(sv)
	return sv.AssignWithoutValues(path, v)
}

// referenceAt returns the pure variable reference that the value at path in r is, if it
// is one, and whether r holds it as a reference rather than as a string.
func referenceAt(r *Root, v structvar.View, path *structpath.PathNode) (string, bool, bool) {
	if ref := r.ReferenceAt(path); ref != "" {
		return ref, true, true
	}
	s, ok := v.AsString()
	if !ok || !structvar.IsPureVariableReference(s) {
		return "", false, false
	}
	return s, false, true
}

// complexVariableReference returns the variable name if ref is exactly ${var.<name>}
// or ${variables.<name>.value} and that variable is of complex type.
func complexVariableReference(variables structvar.View, ref string) (string, bool) {
	p, ok := structpath.PureReferenceToPath(ref)
	if !ok {
		return "", false
	}
	key := func(i int) string {
		k, _ := p.AsSlice()[i].StringKey()
		return k
	}
	isWholeValue := (p.Len() == 2 && key(0) == "var") ||
		(p.Len() == 3 && key(0) == "variables" && key(2) == "value")
	if !isWholeValue {
		return "", false
	}
	name := key(1)
	typ, ok := variables.Get(name).Get("type").AsString()
	if !ok || typ != string(variable.VariableTypeComplex) {
		return "", false
	}
	return name, true
}

// complexVariableValue returns the map or sequence value of the complex variable
// that ref refers to.
func complexVariableValue(definition structvar.View, name, ref string, variableValue VariableValueFunc) (structvar.View, error) {
	value, err := variableValue(name, definition)
	if errors.Is(err, ErrSensitiveVariable) {
		return structvar.View{}, fmt.Errorf("it is set to %s, a sensitive variable", ref)
	}
	if errors.Is(err, ErrSensitivityUnknown) {
		return structvar.View{}, fmt.Errorf("it is set to %s, and the bundle may run Python code, which can make that variable sensitive; set targets.<target>.variables.%s.default to replace the whole value instead", ref, name)
	}
	if err != nil {
		return structvar.View{}, err
	}
	switch value.Kind() {
	case structvar.KindMap, structvar.KindSequence:
		return value, nil
	case structvar.KindInvalid, structvar.KindNil:
		return structvar.View{}, fmt.Errorf("it is set to %s, which is defined with a lookup", ref)
	default:
		// A reference is configuration, not a value, so it is shown.
		if s, ok := value.AsString(); ok && structvar.ContainsVariableReference(s) {
			return structvar.View{}, fmt.Errorf("it is set to %s, which is defined as %s; set targets.<target>.variables.%s.default to replace the whole value instead", ref, s, name)
		}
		return structvar.View{}, fmt.Errorf("it is set to %s, whose value is not a map or a sequence; set targets.<target>.variables.%s.default to replace the whole value instead", ref, name)
	}
}
