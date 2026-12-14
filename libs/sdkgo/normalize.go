package sdkgo

import (
	"fmt"

	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/convert"
	"github.com/databricks/cli/libs/flags"
)

// normalizeMessage is convert.Normalize for a message of sdk-go, whose structs have no
// JSON tags: it walks the message by schema in m and gives the same conversions and
// diagnostics. Each scalar, and each value that isn't the object or array its type
// needs, goes through convert.NormalizeAt itself. It also fails on the text of a bytes
// field that sdk-go can't send (checkBase64).
func normalizeMessage(m *Mapping, schema string, src dyn.Value) (dyn.Value, diag.Diagnostics) {
	return normalizer{mapping: m}.object(schema, src, dyn.EmptyPath)
}

type normalizer struct {
	mapping *Mapping
}

// classicZero holds, for each JSON type that convert.Normalize handles without a walk,
// a value of the Go type that the classic SDK uses for it. An enum is a string in both
// SDKs, and the classic SDK's well-known types are SDK native types, which
// convert.Normalize handles as strings.
var classicZero = map[JSONType]any{
	JSONTypeString:    "",
	JSONTypeTimestamp: "",
	JSONTypeDuration:  "",
	JSONTypeFieldMask: "",
	JSONTypeBytes:     "",
	JSONTypeBoolean:   false,
	JSONTypeInteger:   int64(0),
	JSONTypeNumber:    float64(0),
	JSONTypeAny:       (*any)(nil),
}

func (n normalizer) field(f *Field, src dyn.Value, path dyn.Path) (dyn.Value, diag.Diagnostics) {
	switch f.Type {
	case JSONTypeArray:
		return n.array(f.Items, f.Ref, src, path)
	case JSONTypeMap:
		return n.dict(f.Items, f.Ref, src, path)
	default:
		return n.value(f.Type, f.Ref, src, path)
	}
}

// value normalizes a value that is not an array or a map, where ref is the Schemas key
// of an object.
func (n normalizer) value(typ JSONType, ref string, src dyn.Value, path dyn.Path) (dyn.Value, diag.Diagnostics) {
	if typ == JSONTypeObject {
		// An object without a schema is a Struct, a map of any JSON values.
		if ref == "" {
			return n.dict(JSONTypeAny, "", src, path)
		}
		return n.object(ref, src, path)
	}
	zero, ok := classicZero[typ]
	if !ok {
		return dyn.InvalidValue, diag.Errorf("unsupported climod type %q at %s", typ, path)
	}
	nv, diags := convert.NormalizeAt(zero, src, path)
	if typ == JSONTypeBytes && nv.Kind() == dyn.KindString {
		if d := checkBase64(nv, path); d != nil {
			return dyn.InvalidValue, diags.Append(*d)
		}
	}
	return nv, diags
}

// checkBase64 returns the error of a bytes field whose text sdk-go can't send, or nil.
// The classic SDK sends the text as it is, and sdk-go writes the canonical base64 of the
// bytes and leaves out an empty field, so it takes only canonical base64 that isn't
// empty, as a flag and an argument do.
func checkBase64(v dyn.Value, path dyn.Path) *diag.Diagnostic {
	s := v.MustString()
	reason := "must not be empty"
	if s != "" {
		_, err := flags.DecodeBase64(s)
		if err == nil {
			return nil
		}
		reason = err.Error()
	}
	return &diag.Diagnostic{
		Severity:  diag.Error,
		Summary:   fmt.Sprintf("invalid %s: %s", path, reason),
		Locations: []diag.Location{v.Location()},
		Paths:     dyn.ToStructPaths(path),
	}
}

func (n normalizer) object(schema string, src dyn.Value, path dyn.Path) (dyn.Value, diag.Diagnostics) {
	s, ok := n.mapping.Schemas[schema]
	if !ok {
		return dyn.InvalidValue, diag.Errorf("climod mapping has no schema %q", schema)
	}
	if src.Kind() != dyn.KindMap {
		return convert.NormalizeAt(map[string]any(nil), src, path)
	}

	var diags diag.Diagnostics
	out := dyn.NewMapping()
	for _, pair := range src.MustMap().Pairs() {
		name := pair.Key.MustString()
		f, ok := s.Fields[name]
		if !ok {
			// JSON has no YAML anchors, which convert.Normalize doesn't warn on.
			_, hasValueFrom := s.Fields["value_from"]
			diags = diags.Append(convert.UnknownFieldWarning(pair.Key, hasValueFrom, path))
			continue
		}
		nv, fieldDiags := n.field(f, pair.Value, path.Append(dyn.Key(name)))
		diags = diags.Extend(fieldDiags)
		// Skip the field if it cannot be normalized.
		if !nv.IsValid() {
			continue
		}
		out.SetLoc(name, pair.Key.Locations(), nv)
	}
	return dyn.NewValue(out, src.Locations()), diags
}

// dict normalizes a map, where items and ref give the type of its values.
func (n normalizer) dict(items JSONType, ref string, src dyn.Value, path dyn.Path) (dyn.Value, diag.Diagnostics) {
	if src.Kind() != dyn.KindMap {
		return convert.NormalizeAt(map[string]any(nil), src, path)
	}

	var diags diag.Diagnostics
	out := dyn.NewMapping()
	for _, pair := range src.MustMap().Pairs() {
		key := pair.Key.MustString()
		nv, valueDiags := n.value(items, ref, pair.Value, path.Append(dyn.Key(key)))
		diags = diags.Extend(valueDiags)
		// Skip the value if it cannot be normalized.
		if !nv.IsValid() {
			continue
		}
		out.SetLoc(key, pair.Key.Locations(), nv)
	}
	return dyn.NewValue(out, src.Locations()), diags
}

// array normalizes an array, where items and ref give the type of its elements.
func (n normalizer) array(items JSONType, ref string, src dyn.Value, path dyn.Path) (dyn.Value, diag.Diagnostics) {
	if src.Kind() != dyn.KindSequence {
		return convert.NormalizeAt([]any(nil), src, path)
	}

	var diags diag.Diagnostics
	out := make([]dyn.Value, 0, len(src.MustSequence()))
	for _, v := range src.MustSequence() {
		nv, elemDiags := n.value(items, ref, v, path.Append(dyn.Index(len(out))))
		diags = diags.Extend(elemDiags)
		// Skip the element if it cannot be normalized.
		if !nv.IsValid() {
			continue
		}
		out = append(out, nv)
	}
	return dyn.NewValue(out, src.Locations()), diags
}
