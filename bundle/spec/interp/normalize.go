package interp

import (
	"fmt"
	"reflect"
	"strconv"

	"github.com/databricks/cli/bundle/spec/rt"
	"github.com/databricks/cli/libs/diag"
)

// nativeStringTypes are the SDK types that are written as a string (a duration, a timestamp, a field
// mask): the normalization reads them as strings (libs/dyn/convert/sdk_native_types.go).
var nativeStringTypes = map[string]bool{
	"github.com/databricks/databricks-sdk-go/common/types/duration.Duration":   true,
	"github.com/databricks/databricks-sdk-go/common/types/time.Time":           true,
	"github.com/databricks/databricks-sdk-go/common/types/fieldmask.FieldMask": true,
}

// normalize is L2 of the spec, the kernel part: the value a file wrote is read against the schema
// type t. A value of the wrong kind and a key the schema does not have are dropped with a warning; a
// string that is one whole reference fits any type; a scalar is converted to the type of its field.
// The messages and the drops are those of libs/dyn/convert/normalize.go. ok is false for a value that
// is dropped.
func (in *Interp) normalize(t reflect.Type, p path, v *Value) (out *Value, ok bool) {
	// A shorthand that the spec rewrites at load (L8) is rewritten before the value is read against its
	// type, as Go does (rewriteShorthands, then convert.Normalize).
	if r := in.loadInput(p); r != nil {
		if n := in.runValue(r, p, v, true); n.IsSet() {
			if p[0].Key == "environments" && (v.K == mapv || v.K == list) && n.Get("default") == v {
				// Δ58: Go's rewrite under the old name leaves a list or a map, unless the variable is complex
				if typ, _ := in.fileTree.Get("variables").Get(p[len(p)-1].Key).Get("type").Text(); typ != "complex" {
					in.Marks["Δ58"]++
				}
			}
			v = n
		}
	}
	t = deref(t)
	switch t.Kind() {
	case reflect.Struct:
		if nativeStringTypes[t.PkgPath()+"."+t.Name()] {
			return in.normalizeString(p, v)
		}
		return in.normalizeStruct(t, p, v)
	case reflect.Map:
		if v.K == mapv {
			res := &Value{K: mapv, Fields: map[string]*Value{}, Loc: v.Loc, Anchor: v.Anchor, KeyLoc: v.KeyLoc}
			for _, k := range v.Keys {
				if c, ok := in.normalize(t.Elem(), p.with(seg{Key: k}), v.Fields[k]); ok {
					res.Set(k, c)
				}
			}
			return res, true
		}
		return in.container(p, v, "map")
	case reflect.Slice:
		if v.K == list {
			res := &Value{K: list, Loc: v.Loc, Anchor: v.Anchor}
			for _, e := range v.Elems {
				if c, ok := in.normalize(t.Elem(), p.with(seg{Idx: len(res.Elems), IsIdx: true}), e); ok {
					res.Elems = append(res.Elems, c)
				}
			}
			return res, true
		}
		return in.container(p, v, "sequence")
	case reflect.String:
		return in.normalizeString(p, v)
	case reflect.Bool:
		return in.normalizeBool(p, v)
	case reflect.Int, reflect.Int32, reflect.Int64:
		return in.normalizeInt(p, v)
	case reflect.Float32, reflect.Float64:
		return in.normalizeFloat(p, v)
	default:
	}
	// An interface field (any) takes the value as it is.
	return v, true
}

// container is a value that is not of the container kind a field needs: a null and a whole reference
// are kept, anything else is dropped with a warning.
func (in *Interp) container(p path, v *Value, expected string) (*Value, bool) {
	if v.K == absent || isWholeRef(v) {
		return v, true
	}
	in.warnAt(p, v.Loc, fmt.Sprintf("expected %s, found %s", expected, kindName(v)))
	return nil, false
}

func (in *Interp) normalizeStruct(t reflect.Type, p path, v *Value) (*Value, bool) {
	if v.K != mapv {
		return in.container(p, v, "map")
	}
	res := &Value{K: mapv, Fields: map[string]*Value{}, Loc: v.Loc, Anchor: v.Anchor}
	_, hasValueFrom := jsonField(t, "value_from")
	for _, k := range v.Keys {
		f, ok := jsonField(t, k)
		if !ok {
			c := v.Fields[k]
			switch {
			case isAnchorContainer(c):
			case k == "valueFrom" && hasValueFrom:
				in.warnAt(p, v.KeyLoc[k], "Use 'value_from' instead of 'valueFrom'")
				in.Diags[len(in.Diags)-1].Detail = "The field 'valueFrom' should be 'value_from' (snake_case). The 'valueFrom' field will be ignored."
			default:
				in.warnAt(p, v.KeyLoc[k], "unknown field: "+k)
			}
			continue
		}
		if c, ok := in.normalize(f.Type, p.with(seg{Key: k}), v.Fields[k]); ok {
			res.Set(k, c)
			if res.KeyLoc == nil {
				res.KeyLoc = map[string]Loc{}
			}
			res.KeyLoc[k] = v.KeyLoc[k]
		}
	}
	return res, true
}

// isAnchorContainer is a YAML anchor, or a non-empty map or list made of anchors only: a block that
// defines values to reuse, which is not an unknown field.
func isAnchorContainer(v *Value) bool {
	if v.Anchor {
		return true
	}
	var elems []*Value
	switch v.K {
	case list:
		elems = v.Elems
	case mapv:
		for _, k := range v.Keys {
			elems = append(elems, v.Fields[k])
		}
	default:
		return false
	}
	if len(elems) == 0 {
		return false
	}
	for _, e := range elems {
		if !isAnchorContainer(e) {
			return false
		}
	}
	return true
}

func isWholeRef(v *Value) bool {
	s, ok := v.V.(string)
	return ok && v.K == scalar && rt.IsPure(s)
}

func (in *Interp) scalarMismatch(p path, v *Value, expected string) (*Value, bool) {
	if v.K == absent {
		in.warnAt(p, v.Loc, fmt.Sprintf("expected a %s value, found null", expected))
		return nil, false
	}
	in.warnAt(p, v.Loc, fmt.Sprintf("expected %s, found %s", expected, kindName(v)))
	return nil, false
}

func (in *Interp) normalizeString(p path, v *Value) (*Value, bool) {
	if v.K != scalar {
		return in.scalarMismatch(p, v, "string")
	}
	c := *v
	switch x := v.V.(type) {
	case bool:
		c.V = strconv.FormatBool(x)
	case int64:
		c.V = strconv.FormatInt(x, 10)
	case float64:
		c.V = strconv.FormatFloat(x, 'f', -1, 64)
	}
	return &c, true
}

func (in *Interp) normalizeBool(p path, v *Value) (*Value, bool) {
	if v.K != scalar {
		return in.scalarMismatch(p, v, "bool")
	}
	c := *v
	switch x := v.V.(type) {
	case bool:
		return v, true
	case string:
		// See https://yaml.org/type/bool.html.
		switch x {
		case "true", "True", "TRUE", "y", "Y", "yes", "Yes", "YES", "on", "On", "ON":
			c.V = true
			return &c, true
		case "false", "False", "FALSE", "n", "N", "no", "No", "NO", "off", "Off", "OFF":
			c.V = false
			return &c, true
		}
		if rt.IsPure(x) {
			return v, true
		}
	}
	return in.scalarMismatch(p, v, "bool")
}

func (in *Interp) normalizeInt(p path, v *Value) (*Value, bool) {
	if v.K != scalar {
		return in.scalarMismatch(p, v, "int")
	}
	c := *v
	switch x := v.V.(type) {
	case int64:
		return v, true
	case float64:
		if x != float64(int64(x)) {
			in.warnAt(p, v.Loc, fmt.Sprintf("cannot accurately represent %s as integer due to precision loss", in.shown(`"%g"`, x)))
			return nil, false
		}
		c.V = int64(x)
		return &c, true
	case string:
		n, err := strconv.ParseInt(x, 10, 64)
		if err == nil {
			c.V = n
			return &c, true
		}
		if rt.IsPure(x) {
			return v, true
		}
		in.warnAt(p, v.Loc, fmt.Sprintf("cannot parse %s as an integer", in.shown("%q", x)))
		return nil, false
	}
	return in.scalarMismatch(p, v, "int")
}

func (in *Interp) normalizeFloat(p path, v *Value) (*Value, bool) {
	if v.K != scalar {
		return in.scalarMismatch(p, v, "float")
	}
	c := *v
	switch x := v.V.(type) {
	case float64:
		return v, true
	case int64:
		if x != int64(float64(x)) {
			in.warnAt(p, v.Loc, fmt.Sprintf("cannot accurately represent %s as floating point number due to precision loss", in.shown(`"%d"`, x)))
			return nil, false
		}
		c.V = float64(x)
		return &c, true
	case string:
		f, err := strconv.ParseFloat(x, 64)
		if err == nil {
			c.V = f
			return &c, true
		}
		if rt.IsPure(x) {
			return v, true
		}
		in.warnAt(p, v.Loc, fmt.Sprintf("cannot parse %s as a floating point number", in.shown("%q", x)))
		return nil, false
	}
	return in.scalarMismatch(p, v, "float")
}

// kindName names the kind of a value as the warnings do (dyn.Kind).
func kindName(v *Value) string {
	switch v.K {
	case mapv:
		return "map"
	case list:
		return "sequence"
	case scalar:
		switch v.V.(type) {
		case bool:
			return "bool"
		case int64:
			return "int"
		case float64:
			return "float"
		}
		return "string"
	default:
	}
	return "nil"
}

// shown is a value in the text of a warning: the value in the format, or "the value" while a value of a
// complex variable is inlined (L9a), which may be a secret (Go normalize OmitValues).
func (in *Interp) shown(format string, x any) string {
	if in.omitValues {
		return "the value"
	}
	return fmt.Sprintf(format, x)
}

// warnAt reports a warning of the load at a path, where a file wrote the value.
func (in *Interp) warnAt(p path, loc Loc, summary string) {
	// a warning of the normalization about the root itself has the root as its path, not no path
	in.Diags = append(in.Diags, Diag{Severity: diag.Warning, Summary: summary, Path: p, Loc: loc, AtRoot: len(p) == 0})
}

// loadInput is the input rule of the load phase for the field p, other than the `**` normalization.
func (in *Interp) loadInput(p path) *rule {
	if len(p) > 0 && p[0].Key == "environments" {
		// Δ58: a section under the old name of targets has the rules of targets
		p = append(path{seg{Key: "targets"}}, p[1:]...)
	}
	for _, r := range in.rules {
		if r.kind == "input" && r.phase == phaseLoad && !onlyDeep(r.pats) && matchAny(r.pats, p) {
			return r
		}
	}
	return nil
}
