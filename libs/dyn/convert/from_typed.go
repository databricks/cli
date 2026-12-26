package convert

import (
	"fmt"
	"reflect"
	"slices"

	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/dynvar"
)

// FromTyped converts changes made in the typed structure w.r.t. the configuration value
// back to the configuration value, retaining existing location information where possible.
//
// It uses the reference value both for location information and to determine if the typed
// value was changed or not. For example, if a struct-by-value field is nil in the reference
// it will be zero-valued in the typed configuration. If it remains zero-valued, this
// function will still emit a nil value in the dynamic representation.
func FromTyped(src any, ref dyn.Value) (dyn.Value, error) {
	return fromTypedValue(reflect.ValueOf(src), ref, false)
}

// fromTypedValue converts srcv. With includeZero, zero values in the typed representation
// resolve to the equivalent zero value in the dynamic representation; without it, they
// resolve to [dyn.NilValue].
//
// This reconciles default values in Go being zero values with values being intentionally set
// to their zero value. We capture zero values in the dynamic configuration if they are 1)
// behind a pointer, 2) a map value, 3) a slice element, in the typed configuration.
func fromTypedValue(srcv reflect.Value, ref dyn.Value, includeZero bool) (dyn.Value, error) {
	// Unwrap interface values (e.g. map/struct fields of type any).
	for srcv.Kind() == reflect.Interface {
		if srcv.IsNil() {
			return dyn.NilValue.WithLocations(ref.Locations()), nil
		}
		srcv = srcv.Elem()
	}

	// Dereference pointer if necessary
	for srcv.Kind() == reflect.Pointer {
		if srcv.IsNil() {
			return dyn.NilValue.WithLocations(ref.Locations()), nil
		}
		srcv = srcv.Elem()

		// If a pointer to a type points to a zero value, we should include
		// that zero value in the dynamic representation.
		// This is because by default a pointer is nil in Go, and it not being nil
		// indicates its value was intentionally set to zero.
		includeZero = true
	}

	var v dyn.Value
	var err error
	switch srcv.Kind() {
	case reflect.Struct:
		// Handle SDK native types using JSON marshaling.
		if slices.Contains(sdkNativeTypes, srcv.Type()) {
			v, err = fromTypedSDKNative(srcv, ref, includeZero)
		} else {
			v, err = fromTypedStruct(srcv, ref, includeZero)
		}
	case reflect.Map:
		v, err = fromTypedMap(srcv, ref)
	case reflect.Slice:
		v, err = fromTypedSlice(srcv, ref)
	case reflect.String:
		v, err = fromTypedString(srcv, ref, includeZero)
	case reflect.Bool:
		v, err = fromTypedBool(srcv, ref, includeZero)
	case reflect.Int, reflect.Int32, reflect.Int64:
		v, err = fromTypedInt(srcv, ref, includeZero)
	case reflect.Float32, reflect.Float64:
		v, err = fromTypedFloat(srcv, ref, includeZero)
	case reflect.Invalid:
		// If the value is untyped and not set (e.g. any type with nil value), we return nil.
		v, err = dyn.NilValue, nil
	default:
		return dyn.InvalidValue, fmt.Errorf("unsupported type: %s", srcv.Kind())
	}

	// Ensure the location metadata is retained.
	if err != nil {
		return dyn.InvalidValue, err
	}
	return v.WithLocations(ref.Locations()), err
}

func fromTypedStruct(src reflect.Value, ref dyn.Value, includeZero bool) (dyn.Value, error) {
	// Check that the reference value is compatible or nil.
	switch ref.Kind() {
	case dyn.KindString:
		// Ignore pure variable references (e.g. ${var.foo}).
		if dynvar.IsPureVariableReference(ref.MustString()) {
			return ref, nil
		}
	case dyn.KindMap, dyn.KindNil:
	default:
		return dyn.InvalidValue, fmt.Errorf("cannot convert struct field to dynamic type %#v: src=%#v ref=%#v", ref.Kind().String(), src, ref.AsAny())
	}

	refm, _ := ref.AsMap()
	refLen := refm.Len()
	matchedRef := 0
	var pairs []dyn.Pair
	info := getStructInfo(src.Type())

	var directFSF []string
	if info.forceSendIdx >= 0 {
		directFSF, _ = reflect.TypeAssert[[]string](src.Field(info.forceSendIdx))
	}

	for i := range info.ordered {
		f := &info.ordered[i]
		var v reflect.Value
		if len(f.index) == 1 {
			v = src.Field(f.index[0])
		} else {
			v = fieldByIndex(src, f.index)
		}
		if !v.IsValid() {
			continue
		}

		vIsZero := v.IsZero()
		var isForced bool
		if !vIsZero {
			isForced = true
		} else if len(f.fsfIndex) == 1 {
			isForced = len(directFSF) > 0 && slices.Contains(directFSF, f.goName)
		} else if len(f.fsfIndex) > 1 {
			isForced = isForceSendByIndex(src, f.fsfIndex, f.goName)
		}

		var pair dyn.Pair
		var ok bool
		if matchedRef < refLen {
			pair, ok = refm.GetPairByString(f.key)
			if ok {
				matchedRef++
			}
		}
		// A zero field that is neither in the reference nor forced converts to nil, which the
		// check below drops, so skip converting it. matchedRef relies on field keys being unique.
		if !ok && vIsZero && !isForced {
			continue
		}

		// Use nil reference if there is no reference for this key
		refloc := pair.Key.Locations()
		refv := pair.Value
		if !ok {
			refloc = nil
			refv = dyn.NilValue
		}

		childIncludeZero := v.Kind() == reflect.Interface

		// Convert the field taking into account the reference value (may be equal to config.NilValue).
		nv, err := fromTypedValue(v, refv, childIncludeZero)
		if err != nil {
			return dyn.InvalidValue, err
		}

		// Either if the key was set in the reference, the field is not zero-valued, OR it's forced
		if ok || nv.Kind() != dyn.KindNil || isForced {
			// If v isZero, it could be because it's a variable reference; so we check that nv is zero as well
			// BUT: always include if it's forced
			if v.Kind() != reflect.Struct && vIsZero && nv.IsZero() && !f.forceEmpty && !isForced {
				continue
			}

			// If the field is forced but nv is nil, convert it to the appropriate zero value
			if isForced && nv.Kind() == dyn.KindNil {
				// Convert the zero value using proper recursive conversion instead of dyn.V() directly
				// This prevents "not handled" panics for complex types like structs, slices, maps, etc.
				// Use refv to preserve location information from the original reference
				nv, err = fromTypedValue(v, refv, true)
				if err != nil {
					return dyn.InvalidValue, err
				}
			}

			if pairs == nil {
				pairs = make([]dyn.Pair, 0, max(refm.Len(), 4))
			}
			pairs = append(pairs, dyn.Pair{Key: dyn.NewValue(f.key, refloc), Value: nv})
		}
	}

	// Return the new mapping if:
	// 1. The mapping has entries (i.e. the struct was not empty).
	// 2. The reference is a map (i.e. the struct was and still is empty).
	// 3. includeZero is set (i.e. the struct is a non-nil pointer).
	if pairs != nil {
		return dyn.V(dyn.NewMappingFromPairs(pairs)), nil
	}
	if ref.Kind() == dyn.KindMap || includeZero {
		return dyn.V(dyn.NewMapping()), nil
	}

	// Otherwise, return nil.
	return dyn.NilValue, nil
}

func fromTypedMap(src reflect.Value, ref dyn.Value) (dyn.Value, error) {
	// Check that the reference value is compatible or nil.
	switch ref.Kind() {
	case dyn.KindString:
		// Ignore pure variable references (e.g. ${var.foo}).
		if dynvar.IsPureVariableReference(ref.MustString()) {
			return ref, nil
		}
	case dyn.KindMap, dyn.KindNil:
	default:
		return dyn.InvalidValue, fmt.Errorf("cannot convert map field to dynamic type %#v: src=%#v ref=%#v", ref.Kind().String(), src, ref.AsAny())
	}

	// Return nil if the map is nil.
	if src.IsNil() {
		return dyn.NilValue, nil
	}

	refm, _ := ref.AsMap()
	pairs := make([]dyn.Pair, 0, src.Len())
	iter := src.MapRange()
	for iter.Next() {
		k := iter.Key().String()
		v := iter.Value()
		pair, ok := refm.GetPairByString(k)
		refloc := pair.Key.Locations()
		refv := pair.Value

		// Use nil reference if there is no reference for this key
		if !ok {
			refloc = nil
			refv = dyn.NilValue
		}

		// Convert entry taking into account the reference value (may be equal to dyn.NilValue).
		nv, err := fromTypedValue(v, refv, true)
		if err != nil {
			return dyn.InvalidValue, err
		}

		// Every entry is represented, even if it is a nil.
		// Otherwise, a map with zero-valued structs would yield a nil as well.
		pairs = append(pairs, dyn.Pair{Key: dyn.NewValue(k, refloc), Value: nv})
	}

	return dyn.V(dyn.NewMappingFromPairs(pairs)), nil
}

func fromTypedSlice(src reflect.Value, ref dyn.Value) (dyn.Value, error) {
	// Check that the reference value is compatible or nil.
	switch ref.Kind() {
	case dyn.KindString:
		// Ignore pure variable references (e.g. ${var.foo}).
		if dynvar.IsPureVariableReference(ref.MustString()) {
			return ref, nil
		}
	case dyn.KindSequence, dyn.KindNil:
	default:
		return dyn.InvalidValue, fmt.Errorf("cannot convert slice field to dynamic type %#v: src=%#v ref=%#v", ref.Kind().String(), src, ref.AsAny())
	}

	// Return nil if the slice is nil.
	if src.IsNil() {
		return dyn.NilValue, nil
	}

	out := make([]dyn.Value, src.Len())
	for i := range src.Len() {
		v := src.Index(i)
		refv := ref.Index(i)

		// Use nil reference if there is no reference for this index.
		if refv.Kind() == dyn.KindInvalid {
			refv = dyn.NilValue
		}

		// Convert entry taking into account the reference value (may be equal to dyn.NilValue).
		nv, err := fromTypedValue(v, refv, true)
		if err != nil {
			return dyn.InvalidValue, err
		}

		out[i] = nv
	}

	return dyn.V(out), nil
}

func fromTypedString(src reflect.Value, ref dyn.Value, includeZero bool) (dyn.Value, error) {
	switch ref.Kind() {
	case dyn.KindString:
		value := src.String()
		if value == ref.MustString() {
			return ref, nil
		}

		return dyn.V(value), nil
	case dyn.KindNil:
		// This field is not set in the reference. We set it to nil if it's zero
		// valued in the typed representation and includeZero is not set.
		if src.IsZero() && !includeZero {
			return dyn.NilValue, nil
		}
		return dyn.V(src.String()), nil
	default:
		// Fall through to the error case.
	}

	return dyn.InvalidValue, fmt.Errorf("cannot convert string field to dynamic type %#v: src=%#v ref=%#v", ref.Kind().String(), src, ref.AsAny())
}

func fromTypedBool(src reflect.Value, ref dyn.Value, includeZero bool) (dyn.Value, error) {
	switch ref.Kind() {
	case dyn.KindBool:
		value := src.Bool()
		if value == ref.MustBool() {
			return ref, nil
		}
		return dyn.V(value), nil
	case dyn.KindNil:
		// This field is not set in the reference. We set it to nil if it's zero
		// valued in the typed representation and includeZero is not set.
		if src.IsZero() && !includeZero {
			return dyn.NilValue, nil
		}
		return dyn.V(src.Bool()), nil
	case dyn.KindString:
		// Ignore pure variable references (e.g. ${var.foo}).
		if dynvar.IsPureVariableReference(ref.MustString()) {
			return ref, nil
		}
	default:
		// Fall through to the error case.
	}

	return dyn.InvalidValue, fmt.Errorf("cannot convert bool field to dynamic type %#v: src=%#v ref=%#v", ref.Kind().String(), src, ref.AsAny())
}

func fromTypedInt(src reflect.Value, ref dyn.Value, includeZero bool) (dyn.Value, error) {
	switch ref.Kind() {
	case dyn.KindInt:
		value := src.Int()
		if value == ref.MustInt() {
			return ref, nil
		}
		return dyn.V(value), nil
	case dyn.KindNil:
		// This field is not set in the reference. We set it to nil if it's zero
		// valued in the typed representation and includeZero is not set.
		if src.IsZero() && !includeZero {
			return dyn.NilValue, nil
		}
		return dyn.V(src.Int()), nil
	case dyn.KindString:
		// Ignore pure variable references (e.g. ${var.foo}).
		if dynvar.IsPureVariableReference(ref.MustString()) {
			return ref, nil
		}
	default:
		// Fall through to the error case.
	}

	return dyn.InvalidValue, fmt.Errorf("cannot convert int field to dynamic type %#v: src=%#v ref=%#v", ref.Kind().String(), src, ref.AsAny())
}

func fromTypedFloat(src reflect.Value, ref dyn.Value, includeZero bool) (dyn.Value, error) {
	switch ref.Kind() {
	case dyn.KindFloat:
		value := src.Float()
		if value == ref.MustFloat() {
			return ref, nil
		}
		return dyn.V(value), nil
	case dyn.KindNil:
		// This field is not set in the reference. We set it to nil if it's zero
		// valued in the typed representation and includeZero is not set.
		if src.IsZero() && !includeZero {
			return dyn.NilValue, nil
		}
		return dyn.V(src.Float()), nil
	case dyn.KindString:
		// Ignore pure variable references (e.g. ${var.foo}).
		if dynvar.IsPureVariableReference(ref.MustString()) {
			return ref, nil
		}
	default:
		// Fall through to the error case.
	}

	return dyn.InvalidValue, fmt.Errorf("cannot convert float field to dynamic type %#v: src=%#v ref=%#v", ref.Kind().String(), src, ref.AsAny())
}
