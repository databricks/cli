package sdkgo

import (
	"encoding/base64"
	"fmt"

	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/convert"
)

// normalizeMessage is convert.Normalize for a message of sdk-go, whose structs have no
// JSON tags: it walks the message by schema in m and gives the same conversions and
// diagnostics. Each scalar, and each value that isn't the object or array its type
// needs, goes through convert.NormalizeAt itself. The text of a bytes field with a
// Base64 decoder becomes the canonical base64 of its bytes (canonicalBase64).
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
	return convert.NormalizeAt(zero, src, path)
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
		fieldPath := path.Append(dyn.Key(name))
		nv, fieldDiags := n.field(f, pair.Value, fieldPath)
		if f.Base64 != nil && nv.Kind() == dyn.KindString {
			var d *diag.Diagnostic
			nv, d = canonicalBase64(f.Base64, nv, fieldPath)
			if d != nil {
				fieldDiags = fieldDiags.Append(*d)
			}
		}
		diags = diags.Extend(fieldDiags)
		// Skip the field if it cannot be normalized.
		if !nv.IsValid() {
			continue
		}
		out.SetLoc(name, pair.Key.Locations(), nv)
	}
	return dyn.NewValue(out, src.Locations()), diags
}

// canonicalBase64 returns the canonical base64 of the bytes that decode takes from v, the
// text of a bytes field, which sdk-go's UnmarshalJSON decodes back to them. The classic
// command sends the text as the user gives it, and decode takes the text that the
// field's server takes, so the server decodes the same bytes from either request. It
// fails on text that decode refuses, and on text without bytes, which sdk-go leaves out
// of the request where the classic command sends it.
func canonicalBase64(
	decode func(string) ([]byte, error), v dyn.Value, path dyn.Path,
) (dyn.Value, *diag.Diagnostic) {
	b, err := decode(v.MustString())
	var reason string
	switch {
	case err != nil:
		reason = err.Error()
	case len(b) == 0:
		reason = "must not be empty"
	default:
		return dyn.NewValue(base64.StdEncoding.EncodeToString(b), v.Locations()), nil
	}
	return dyn.InvalidValue, &diag.Diagnostic{
		Severity:  diag.Error,
		Summary:   fmt.Sprintf("invalid %s: %s", path, reason),
		Locations: v.Locations(),
		Paths:     dyn.ToStructPaths(path),
	}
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
