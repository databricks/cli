package convert

import (
	"reflect"

	"github.com/databricks/cli/libs/climod"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/dynvar"
)

// NormalizeMessage is [Normalize] for a message of the modular Go SDK, whose
// structs have no JSON tags. It reads the message's fields and their JSON types
// from the climod mapping, where schema is the message's key in m.Schemas, with
// the same conversions and diagnostics as [Normalize].
func NormalizeMessage(m *climod.Mapping, schema string, src dyn.Value) (dyn.Value, diag.Diagnostics) {
	return climodNormalizer{mapping: m}.normalizeObject(schema, src, dyn.EmptyPath)
}

type climodNormalizer struct {
	mapping *climod.Mapping
}

func (c climodNormalizer) normalizeField(f *climod.Field, src dyn.Value, path dyn.Path) (dyn.Value, diag.Diagnostics) {
	switch f.Type {
	case climod.TypeArray:
		return c.normalizeArray(f.Items, f.Ref, src, path)
	case climod.TypeMap:
		return c.normalizeMap(f.Items, f.Ref, src, path)
	default:
		return c.normalizeValue(f.Type, f.Ref, src, path)
	}
}

// normalizeValue normalizes a value that is not an array or a map, where ref
// is the Schemas key of an object.
func (c climodNormalizer) normalizeValue(typ climod.Type, ref string, src dyn.Value, path dyn.Path) (dyn.Value, diag.Diagnostics) {
	var n normalizeOptions
	switch typ {
	case climod.TypeObject:
		// An object without a schema is a Struct, a map of any JSON values.
		if ref == "" {
			return c.normalizeMap(climod.TypeAny, "", src, path)
		}
		return c.normalizeObject(ref, src, path)
	// An enum is a string here, as it is in the classic SDK. The classic SDK's
	// well-known types are SDK native types, which [Normalize] handles as strings.
	case climod.TypeString, climod.TypeTimestamp, climod.TypeDuration, climod.TypeFieldMask, climod.TypeBytes:
		return n.normalizeString(reflect.TypeFor[string](), src, path)
	case climod.TypeBoolean:
		return n.normalizeBool(reflect.TypeFor[bool](), src, path)
	case climod.TypeInteger:
		return n.normalizeInt(reflect.TypeFor[int64](), src, path)
	case climod.TypeNumber:
		return n.normalizeFloat(reflect.TypeFor[float64](), src, path)
	case climod.TypeAny:
		return n.normalizeInterface(reflect.TypeFor[any](), src, path)
	default:
		return dyn.InvalidValue, diag.Errorf("unsupported climod type %q at %s", typ, path)
	}
}

// normalizeObject follows normalizeStruct, with the fields of the schema
// instead of the fields of a Go struct.
func (c climodNormalizer) normalizeObject(schema string, src dyn.Value, path dyn.Path) (dyn.Value, diag.Diagnostics) {
	s, ok := c.mapping.Schemas[schema]
	if !ok {
		return dyn.InvalidValue, diag.Errorf("climod mapping has no schema %q", schema)
	}

	var diags diag.Diagnostics

	switch src.Kind() {
	case dyn.KindMap:
		out := dyn.NewMapping()
		for _, pair := range src.MustMap().Pairs() {
			pk := pair.Key
			pv := pair.Value

			fieldName := pk.MustString()
			f, ok := s.Fields[fieldName]
			if !ok {
				if !isAnchorContainer(pv) {
					// Special case: provide a more helpful message for "valueFrom" vs "value_from"
					if fieldName == "valueFrom" {
						if _, hasValueFrom := s.Fields["value_from"]; hasValueFrom {
							diags = diags.Append(diag.Diagnostic{
								Severity:  diag.Warning,
								Summary:   "Use 'value_from' instead of 'valueFrom'",
								Detail:    "The field 'valueFrom' should be 'value_from' (snake_case). The 'valueFrom' field will be ignored.",
								Locations: pk.Locations(),
								Paths:     dyn.ToStructPaths(path),
							})
							continue
						}
					}

					diags = diags.Append(diag.Diagnostic{
						Severity:  diag.Warning,
						Summary:   "unknown field: " + fieldName,
						Locations: pk.Locations(),
						Paths:     dyn.ToStructPaths(path),
					})
				}
				continue
			}

			nv, err := c.normalizeField(f, pv, path.Append(dyn.Key(fieldName)))
			if err != nil {
				diags = diags.Extend(err)
				// Skip the element if it cannot be normalized.
				if !nv.IsValid() {
					continue
				}
			}

			out.SetLoc(fieldName, pk.Locations(), nv)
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

// normalizeMap follows the classic normalizeMap, where items and ref give the type
// of its values.
func (c climodNormalizer) normalizeMap(items climod.Type, ref string, src dyn.Value, path dyn.Path) (dyn.Value, diag.Diagnostics) {
	var diags diag.Diagnostics

	switch src.Kind() {
	case dyn.KindMap:
		out := dyn.NewMapping()
		for _, pair := range src.MustMap().Pairs() {
			pk := pair.Key
			pv := pair.Value

			// Normalize the value according to the map element type.
			nv, err := c.normalizeValue(items, ref, pv, path.Append(dyn.Key(pk.MustString())))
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

// normalizeArray follows the classic normalizeSlice, where items and ref give the
// type of its elements.
func (c climodNormalizer) normalizeArray(items climod.Type, ref string, src dyn.Value, path dyn.Path) (dyn.Value, diag.Diagnostics) {
	var diags diag.Diagnostics

	switch src.Kind() {
	case dyn.KindSequence:
		out := make([]dyn.Value, 0, len(src.MustSequence()))
		for _, v := range src.MustSequence() {
			// Normalize the value according to the slice element type.
			v, err := c.normalizeValue(items, ref, v, path.Append(dyn.Index(len(out))))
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
