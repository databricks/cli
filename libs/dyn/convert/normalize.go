package convert

import (
	"fmt"
	"reflect"
	"slices"
	"strconv"

	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/dynvar"
)

// NormalizeOption is the type for options that can be passed to Normalize.
type NormalizeOption int

const (
	// IncludeMissingFields causes the normalization to include fields that defined on the given
	// type but are missing in the source value. They are included with their zero values.
	IncludeMissingFields NormalizeOption = iota

	// DropEmptyStrings drops struct fields whose value is an empty string, unless
	// the field is tagged without omitempty (i.e. its zero value must be sent).
	// This mirrors JSON serialization, where an omitempty string field set to ""
	// is omitted from the request. Without this, an explicitly-set "" reaches
	// ToTyped, which force-sends it, and the backend rejects it (e.g.
	// "'' is not a valid cluster policy ID").
	DropEmptyStrings

	// OmitValues leaves the input values out of diagnostic messages, for input that may
	// hold a secret.
	OmitValues
)

type normalizeOptions struct {
	includeMissingFields bool
	dropEmptyStrings     bool
	omitValues           bool
}

// quote returns the quoted value for a diagnostic message, or "the value" with OmitValues.
func (n normalizeOptions) quote(v any) string {
	if n.omitValues {
		return "the value"
	}
	return fmt.Sprintf("%q", fmt.Sprint(v))
}

func Normalize(dst any, src dyn.Value, opts ...NormalizeOption) (dyn.Value, diag.Diagnostics) {
	var n normalizeOptions
	for _, opt := range opts {
		switch opt {
		case IncludeMissingFields:
			n.includeMissingFields = true
		case DropEmptyStrings:
			n.dropEmptyStrings = true
		case OmitValues:
			n.omitValues = true
		}
	}

	return n.normalizeType(reflect.TypeOf(dst), src, []reflect.Type{}, dyn.EmptyPath)
}

func (n normalizeOptions) normalizeType(typ reflect.Type, src dyn.Value, seen []reflect.Type, path dyn.Path) (dyn.Value, diag.Diagnostics) {
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}

	switch typ.Kind() {
	case reflect.Struct:
		// Handle SDK native types as strings since they use custom JSON marshaling.
		if slices.Contains(sdkNativeTypes, typ) {
			return n.normalizeString(reflect.TypeFor[string](), src, path)
		}
		return n.normalizeStruct(typ, src, append(seen, typ), path)
	case reflect.Map:
		return n.normalizeMap(typ, src, append(seen, typ), path)
	case reflect.Slice:
		return n.normalizeSlice(typ, src, append(seen, typ), path)
	case reflect.String:
		return n.normalizeString(typ, src, path)
	case reflect.Bool:
		return n.normalizeBool(typ, src, path)
	case reflect.Int, reflect.Int32, reflect.Int64:
		return n.normalizeInt(typ, src, path)
	case reflect.Float32, reflect.Float64:
		return n.normalizeFloat(typ, src, path)
	case reflect.Interface:
		return n.normalizeInterface(typ, src, path)
	default:
		// Fall through to the error case.
	}

	return dyn.InvalidValue, diag.Errorf("unsupported type: %s", typ.Kind())
}

func nullWarning(expected dyn.Kind, src dyn.Value, path dyn.Path) diag.Diagnostic {
	return diag.Diagnostic{
		Severity:  diag.Warning,
		Summary:   fmt.Sprintf("expected a %s value, found null", expected),
		Locations: []diag.Location{src.Location()},
		Paths:     dyn.ToStructPaths(path),
	}
}

func typeMismatch(expected dyn.Kind, src dyn.Value, path dyn.Path) diag.Diagnostic {
	return diag.Diagnostic{
		Severity:  diag.Warning,
		Summary:   fmt.Sprintf("expected %s, found %s", expected, src.Kind()),
		Locations: []diag.Location{src.Location()},
		Paths:     dyn.ToStructPaths(path),
	}
}

// isAnchorContainer reports whether v is a YAML anchor or a non-empty
// sequence/map composed entirely of anchor containers. Anchors define reusable
// blocks and must not trigger "unknown field" warnings, including when nested
// inside a container.
func isAnchorContainer(v dyn.Value) bool {
	if v.IsAnchor() {
		return true
	}

	var elements []dyn.Value
	switch v.Kind() {
	case dyn.KindSequence:
		elements = v.MustSequence()
	case dyn.KindMap:
		elements = v.MustMap().Values()
	default:
		return false
	}

	if len(elements) == 0 {
		return false
	}
	for _, e := range elements {
		if !isAnchorContainer(e) {
			return false
		}
	}
	return true
}

// unknownFieldWarning is the warning for key, a field that the struct at path doesn't
// have. hasValueFrom reports whether the struct has a value_from field, which a
// valueFrom key gets a more helpful message for. The texts are repeated in
// libs/sdkgo/normalize.go; keep them in sync.
func unknownFieldWarning(key dyn.Value, hasValueFrom bool, path dyn.Path) diag.Diagnostic {
	name := key.MustString()
	if name == "valueFrom" && hasValueFrom {
		return diag.Diagnostic{
			Severity:  diag.Warning,
			Summary:   "Use 'value_from' instead of 'valueFrom'",
			Detail:    "The field 'valueFrom' should be 'value_from' (snake_case). The 'valueFrom' field will be ignored.",
			Locations: key.Locations(),
			Paths:     dyn.ToStructPaths(path),
		}
	}
	return diag.Diagnostic{
		Severity:  diag.Warning,
		Summary:   "unknown field: " + name,
		Locations: key.Locations(),
		Paths:     dyn.ToStructPaths(path),
	}
}

func (n normalizeOptions) normalizeStruct(typ reflect.Type, src dyn.Value, seen []reflect.Type, path dyn.Path) (dyn.Value, diag.Diagnostics) {
	var diags diag.Diagnostics

	switch src.Kind() {
	case dyn.KindMap:
		out := dyn.NewMapping()
		info := getStructInfo(typ)
		for _, pair := range src.MustMap().Pairs() {
			pk := pair.Key
			pv := pair.Value

			fieldName := pk.MustString()
			index, ok := info.Fields[fieldName]
			if !ok {
				if !isAnchorContainer(pv) {
					_, hasValueFrom := info.Fields["value_from"]
					diags = diags.Append(unknownFieldWarning(pk, hasValueFrom, path))
				}
				continue
			}

			// Normalize the value according to the field type.
			nv, err := n.normalizeType(typ.FieldByIndex(index).Type, pv, seen, path.Append(dyn.Key(pk.MustString())))
			if err != nil {
				diags = diags.Extend(err)
				// Skip the element if it cannot be normalized.
				if !nv.IsValid() {
					continue
				}
			}

			// Drop an empty string on an omitempty field so it is not force-sent
			// to the backend (see DropEmptyStrings). ForceEmpty marks fields whose
			// zero value must be kept, so those are left in place.
			if n.dropEmptyStrings && !info.ForceEmpty[fieldName] {
				if s, ok := nv.AsString(); ok && s == "" {
					continue
				}
			}

			out.SetLoc(pk.MustString(), pk.Locations(), nv)
		}

		// Return the normalized value if missing fields are not included.
		if !n.includeMissingFields {
			return dyn.NewValue(out, src.Locations()), diags
		}

		// Populate missing fields with their zero values.
		for k, index := range info.Fields {
			if _, ok := out.GetByString(k); ok {
				continue
			}

			// Optionally dereference pointers to get the underlying field type.
			ftyp := typ.FieldByIndex(index).Type
			for ftyp.Kind() == reflect.Pointer {
				ftyp = ftyp.Elem()
			}

			// Skip field if we have already seen its type to avoid infinite recursion
			// when filling in the zero value of a recursive type.
			if slices.Contains(seen, ftyp) {
				continue
			}

			var v dyn.Value
			switch ftyp.Kind() {
			case reflect.Struct, reflect.Map:
				v, _ = n.normalizeType(ftyp, dyn.V(map[string]dyn.Value{}), seen, path.Append(dyn.Key(k)))
			case reflect.Slice:
				v, _ = n.normalizeType(ftyp, dyn.V([]dyn.Value{}), seen, path.Append(dyn.Key(k)))
			case reflect.String:
				v, _ = n.normalizeType(ftyp, dyn.V(""), seen, path.Append(dyn.Key(k)))
			case reflect.Bool:
				v, _ = n.normalizeType(ftyp, dyn.V(false), seen, path.Append(dyn.Key(k)))
			case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
				v, _ = n.normalizeType(ftyp, dyn.V(int64(0)), seen, path.Append(dyn.Key(k)))
			case reflect.Float32, reflect.Float64:
				v, _ = n.normalizeType(ftyp, dyn.V(float64(0)), seen, path.Append(dyn.Key(k)))
			default:
				// Skip fields for which we do not have a natural [dyn.Value] equivalent.
				// For example, we don't handle reflect.Complex* and reflect.Uint* types.
				continue
			}
			if v.IsValid() {
				out.SetLoc(k, nil, v)
			}
		}

		return dyn.NewValue(out, src.Locations()), diags
	case dyn.KindNil:
		return src, diags

	case dyn.KindString:
		// Return verbatim if it's a pure variable reference.
		if dynvar.IsPureVariableReference(src.MustString()) {
			return src, nil
		}
	default:
		// Fall through to the error case.
	}

	// Cannot interpret as a struct.
	return dyn.InvalidValue, diags.Append(typeMismatch(dyn.KindMap, src, path))
}

func (n normalizeOptions) normalizeMap(typ reflect.Type, src dyn.Value, seen []reflect.Type, path dyn.Path) (dyn.Value, diag.Diagnostics) {
	var diags diag.Diagnostics

	switch src.Kind() {
	case dyn.KindMap:
		out := dyn.NewMapping()
		for _, pair := range src.MustMap().Pairs() {
			pk := pair.Key
			pv := pair.Value

			// Normalize the value according to the map element type.
			nv, err := n.normalizeType(typ.Elem(), pv, seen, path.Append(dyn.Key(pk.MustString())))
			if err != nil {
				diags = diags.Extend(err)
				// Skip the element if it cannot be normalized.
				if !nv.IsValid() {
					continue
				}
			}

			out.SetLoc(pk.MustString(), pk.Locations(), nv)
		}

		return dyn.NewValue(out, src.Locations()), diags
	case dyn.KindNil:
		return src, diags

	case dyn.KindString:
		// Return verbatim if it's a pure variable reference.
		if dynvar.IsPureVariableReference(src.MustString()) {
			return src, nil
		}
	default:
		// Fall through to the error case.
	}

	// Cannot interpret as a map.
	return dyn.InvalidValue, diags.Append(typeMismatch(dyn.KindMap, src, path))
}

func (n normalizeOptions) normalizeSlice(typ reflect.Type, src dyn.Value, seen []reflect.Type, path dyn.Path) (dyn.Value, diag.Diagnostics) {
	var diags diag.Diagnostics

	switch src.Kind() {
	case dyn.KindSequence:
		out := make([]dyn.Value, 0, len(src.MustSequence()))
		for i, v := range src.MustSequence() {
			// Normalize the value according to the slice element type.
			// The path names the element's index in src, not in out, so a diagnostic still
			// points at the right element after earlier ones were dropped in this call.
			// Elements dropped by an earlier Normalize of the same value (bundle config is
			// normalized at load and again after variable resolution) are not in src, so
			// such a path is off by their count; the diagnostic's location stays right.
			v, err := n.normalizeType(typ.Elem(), v, seen, path.Append(dyn.Index(i)))
			if err != nil {
				diags = diags.Extend(err)
				// Skip the element if it cannot be normalized.
				if !v.IsValid() {
					continue
				}
			}

			out = append(out, v)
		}

		return dyn.NewValue(out, src.Locations()), diags
	case dyn.KindNil:
		return src, diags

	case dyn.KindString:
		// Return verbatim if it's a pure variable reference.
		if dynvar.IsPureVariableReference(src.MustString()) {
			return src, nil
		}
	default:
		// Fall through to the error case.
	}

	// Cannot interpret as a slice.
	return dyn.InvalidValue, diags.Append(typeMismatch(dyn.KindSequence, src, path))
}

// The scalar rules of normalizeString, normalizeBool, normalizeInt and normalizeFloat are
// repeated in libs/sdkgo/normalize.go, which doesn't import this package. Keep them in
// sync; TestNormalizeMessageMatchesClassic in libs/sdkgo compares the two.
func (n normalizeOptions) normalizeString(typ reflect.Type, src dyn.Value, path dyn.Path) (dyn.Value, diag.Diagnostics) {
	var diags diag.Diagnostics

	switch src.Kind() {
	case dyn.KindString:
		out := dyn.NewValue(src.MustString(), src.Locations())
		if legacy, ok := src.LegacyText(); ok {
			out = out.WithLegacyText(legacy)
		}
		return out, nil
	case dyn.KindBool:
		return dyn.NewValue(strconv.FormatBool(src.MustBool()), src.Locations()), nil
	case dyn.KindInt:
		formatted := strconv.FormatInt(src.MustInt(), 10)
		return numberString(src, formatted), nil
	case dyn.KindFloat:
		formatted := strconv.FormatFloat(src.MustFloat(), 'f', -1, 64)
		return numberString(src, formatted), nil
	case dyn.KindTime:
		return dyn.NewValue(src.MustTime().String(), src.Locations()), nil
	case dyn.KindNil:
		// Return a warning if the field is present but has a null value.
		return dyn.InvalidValue, diags.Append(nullWarning(dyn.KindString, src, path))
	default:
		// Fall through to the error case.
	}

	return dyn.InvalidValue, diags.Append(typeMismatch(dyn.KindString, src, path))
}

// numberString returns the string for the number src: its source text if the YAML loader
// recorded one, remembering the formatted number earlier CLI versions used instead.
func numberString(src dyn.Value, formatted string) dyn.Value {
	text, ok := src.SourceText()
	if !ok {
		return dyn.NewValue(formatted, src.Locations())
	}
	return dyn.NewValue(text, src.Locations()).WithLegacyText(formatted)
}

func (n normalizeOptions) normalizeBool(typ reflect.Type, src dyn.Value, path dyn.Path) (dyn.Value, diag.Diagnostics) {
	var diags diag.Diagnostics

	switch src.Kind() {
	case dyn.KindBool:
		return dyn.NewValue(src.MustBool(), src.Locations()), nil
	case dyn.KindString:
		// See https://yaml.org/type/bool.html.
		switch src.MustString() {
		case "true", "True", "TRUE", "y", "Y", "yes", "Yes", "YES", "on", "On", "ON":
			return dyn.NewValue(true, src.Locations()), nil
		case "false", "False", "FALSE", "n", "N", "no", "No", "NO", "off", "Off", "OFF":
			return dyn.NewValue(false, src.Locations()), nil
		default:
			// Return verbatim if it's a pure variable reference.
			if dynvar.IsPureVariableReference(src.MustString()) {
				return src, nil
			}

			// Cannot interpret as a boolean.
			return dyn.InvalidValue, diags.Append(typeMismatch(dyn.KindBool, src, path))
		}
	case dyn.KindNil:
		// Return a warning if the field is present but has a null value.
		return dyn.InvalidValue, diags.Append(nullWarning(dyn.KindBool, src, path))
	default:
		// Fall through to the error case.
	}

	return dyn.InvalidValue, diags.Append(typeMismatch(dyn.KindBool, src, path))
}

func (n normalizeOptions) normalizeInt(typ reflect.Type, src dyn.Value, path dyn.Path) (dyn.Value, diag.Diagnostics) {
	var diags diag.Diagnostics

	switch src.Kind() {
	case dyn.KindInt:
		return dyn.NewValue(src.MustInt(), src.Locations()), nil
	case dyn.KindFloat:
		out := int64(src.MustFloat())
		if src.MustFloat() != float64(out) {
			return dyn.InvalidValue, diags.Append(diag.Diagnostic{
				Severity:  diag.Warning,
				Summary:   fmt.Sprintf(`cannot accurately represent %s as integer due to precision loss`, n.quote(strconv.FormatFloat(src.MustFloat(), 'g', -1, 64))),
				Locations: []diag.Location{src.Location()},
				Paths:     dyn.ToStructPaths(path),
			})
		}
		return dyn.NewValue(out, src.Locations()), nil
	case dyn.KindString:
		var err error
		out, err := strconv.ParseInt(src.MustString(), 10, 64)
		if err != nil {
			// Return verbatim if it's a pure variable reference.
			if dynvar.IsPureVariableReference(src.MustString()) {
				return src, nil
			}

			return dyn.InvalidValue, diags.Append(diag.Diagnostic{
				Severity:  diag.Warning,
				Summary:   fmt.Sprintf("cannot parse %s as an integer", n.quote(src.MustString())),
				Locations: []diag.Location{src.Location()},
				Paths:     dyn.ToStructPaths(path),
			})
		}
		return dyn.NewValue(out, src.Locations()), nil
	case dyn.KindNil:
		// Return a warning if the field is present but has a null value.
		return dyn.InvalidValue, diags.Append(nullWarning(dyn.KindInt, src, path))
	default:
		// Fall through to the error case.
	}

	return dyn.InvalidValue, diags.Append(typeMismatch(dyn.KindInt, src, path))
}

func (n normalizeOptions) normalizeFloat(typ reflect.Type, src dyn.Value, path dyn.Path) (dyn.Value, diag.Diagnostics) {
	var diags diag.Diagnostics

	switch src.Kind() {
	case dyn.KindFloat:
		return dyn.NewValue(src.MustFloat(), src.Locations()), nil
	case dyn.KindInt:
		out := float64(src.MustInt())
		if src.MustInt() != int64(out) {
			return dyn.InvalidValue, diags.Append(diag.Diagnostic{
				Severity:  diag.Warning,
				Summary:   fmt.Sprintf(`cannot accurately represent %s as floating point number due to precision loss`, n.quote(src.MustInt())),
				Locations: []diag.Location{src.Location()},
				Paths:     dyn.ToStructPaths(path),
			})
		}
		return dyn.NewValue(out, src.Locations()), nil
	case dyn.KindString:
		var err error
		out, err := strconv.ParseFloat(src.MustString(), 64)
		if err != nil {
			// Return verbatim if it's a pure variable reference.
			if dynvar.IsPureVariableReference(src.MustString()) {
				return src, nil
			}

			return dyn.InvalidValue, diags.Append(diag.Diagnostic{
				Severity:  diag.Warning,
				Summary:   fmt.Sprintf("cannot parse %s as a floating point number", n.quote(src.MustString())),
				Locations: []diag.Location{src.Location()},
				Paths:     dyn.ToStructPaths(path),
			})
		}
		return dyn.NewValue(out, src.Locations()), nil
	case dyn.KindNil:
		// Return a warning if the field is present but has a null value.
		return dyn.InvalidValue, diags.Append(nullWarning(dyn.KindFloat, src, path))
	default:
		// Fall through to the error case.
	}

	return dyn.InvalidValue, diags.Append(typeMismatch(dyn.KindFloat, src, path))
}

func (n normalizeOptions) normalizeInterface(_ reflect.Type, src dyn.Value, path dyn.Path) (dyn.Value, diag.Diagnostics) {
	// Deal with every [dyn.Kind] here to ensure completeness.
	switch src.Kind() {
	case dyn.KindMap, dyn.KindSequence:
		// A [time.Time] nested in a map or sequence cannot be converted back to the
		// dynamic configuration either, so its value is normalized the same way.
		return stringifyTimes(src), nil
	case dyn.KindString:
		// Fall through
	case dyn.KindBool:
		// Fall through
	case dyn.KindInt:
		// Fall through
	case dyn.KindFloat:
		// Fall through
	case dyn.KindTime:
		// Conversion of a time value to an interface{}.
		// The [dyn.Value.AsAny] equivalent for this kind is the [time.Time] struct.
		// If we convert to a typed representation and back again, we cannot distinguish
		// a [time.Time] struct from any other struct.
		//
		// Therefore, we normalize the time value to a string.
		return stringifyTimes(src), nil
	case dyn.KindNil:
		// Fall through
	default:
		return dyn.InvalidValue, diag.Errorf("unsupported kind: %s", src.Kind())
	}

	return src, nil
}

// stringifyTimes replaces every time value in v, v included, with its original string.
func stringifyTimes(v dyn.Value) dyn.Value {
	out, _ := dyn.Walk(v, func(_ dyn.Path, v dyn.Value) (dyn.Value, error) {
		if v.Kind() == dyn.KindTime {
			return dyn.NewValue(v.MustTime().String(), v.Locations()), nil
		}
		return v, nil
	})
	return out
}
