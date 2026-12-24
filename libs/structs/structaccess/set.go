package structaccess

import (
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strconv"

	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structtag"
)

// Set sets the value at the given path inside the target object.
// The target must be a pointer to the object to modify.
func Set(target any, path *structpath.PathNode, value any) error {
	if path.IsRoot() {
		return errors.New("cannot set root value")
	}

	pathLen := path.Len()
	if pathLen == 0 {
		return errors.New("empty path")
	}

	// Validate that target is a pointer
	targetVal := reflect.ValueOf(target)
	if targetVal.Kind() != reflect.Pointer {
		return errors.New("target must be a pointer")
	}

	// For single-level paths, get the target directly
	if pathLen == 1 {
		return setValueAtNode(targetVal.Elem(), path, value)
	}

	// For multi-level paths, get the parent container
	parent := path.Parent()
	if parent == nil {
		return errors.New("failed to get parent path")
	}

	// Get the parent container using getValue, passing the original target
	parentVal, err := getValue(target, parent)
	if err != nil {
		return fmt.Errorf("failed to navigate to parent %s: %w", parent.String(), err)
	}

	// Set the value at the final node
	return setValueAtNode(parentVal, path, value)
}

// SetByString sets the value at the given path string inside the target object.
// This is a convenience function that parses the path string and calls Set.
func SetByString(target any, path string, value any) error {
	if path == "" {
		return errors.New("cannot set empty path")
	}

	pathNode, err := structpath.ParsePath(path)
	if err != nil {
		return err
	}

	return Set(target, pathNode, value)
}

// setValueAtNode sets the value at the specific node in the parent object
func setValueAtNode(parentVal reflect.Value, node *structpath.PathNode, value any) error {
	// Dereference parent if it's a pointer
	for parentVal.Kind() == reflect.Pointer {
		if parentVal.IsNil() {
			return errors.New("parent is nil pointer")
		}
		parentVal = parentVal.Elem()
	}

	valueVal := reflect.ValueOf(value)

	if idx, isIndex := node.Index(); isIndex {
		// If parent is a struct with an EmbeddedSlice field, navigate through it.
		if parentVal.Kind() == reflect.Struct {
			if embed := findEmbedField(parentVal); embed.IsValid() {
				parentVal = embed
			}
		}
		return setArrayElement(parentVal, idx, valueVal)
	}

	// Note: wildcards cannot appear in PathNode (Parse rejects them)

	if key, matchValue, isKeyValue := node.KeyValue(); isKeyValue {
		// Note: EmbeddedSlice doesn't apply here since key-value selectors can't be set targets.
		return fmt.Errorf("cannot set value at key-value selector [%s='%s'] - key-value syntax can only be used for path traversal, not as a final target", key, matchValue)
	}

	if key, hasKey := node.StringKey(); hasKey {
		return setFieldOrMapValue(parentVal, key, valueVal)
	}

	return errors.New("unsupported path node type")
}

// setArrayElement sets an element in an array or slice
func setArrayElement(parentVal reflect.Value, index int, valueVal reflect.Value) error {
	kind := parentVal.Kind()
	if kind != reflect.Slice && kind != reflect.Array {
		return fmt.Errorf("cannot index %s", kind)
	}

	if index < 0 || index >= parentVal.Len() {
		return fmt.Errorf("index %d out of range, length is %d", index, parentVal.Len())
	}

	elemVal := parentVal.Index(index)
	return assignValue(elemVal, valueVal)
}

// setFieldOrMapValue sets a field in a struct or a value in a map, allowing flexible syntax
func setFieldOrMapValue(parentVal reflect.Value, key string, valueVal reflect.Value) error {
	switch parentVal.Kind() {
	case reflect.Struct:
		return setStructField(parentVal, key, valueVal)
	case reflect.Map:
		return setMapValue(parentVal, key, valueVal)
	default:
		return fmt.Errorf("cannot set key %q on %s", key, parentVal.Kind())
	}
}

// setStructField sets a field in a struct and handles ForceSendFields
func setStructField(parentVal reflect.Value, fieldName string, valueVal reflect.Value) error {
	fv, sf, owner, ok := findStructFieldByKey(parentVal, fieldName)
	if !ok {
		return fmt.Errorf("field %q not found in %s", fieldName, parentVal.Type())
	}

	// Check if field is settable
	if !fv.CanSet() {
		return fmt.Errorf("field %q cannot be set", sf.Name)
	}

	// Assign first: a value that cannot be converted must leave the struct exactly as it was.
	converted, err := convertValue(valueVal, fv.Type())
	if err != nil {
		return err
	}
	if err := assignValue(fv, converted); err != nil {
		return err
	}

	// ForceSendFields is decided from the converted value, not the caller's: setting an
	// omitempty int64 from the string "0" stores 0, which is empty and must be forced, while
	// the string "0" is not empty and would have left the field to be omitted.
	if !valueVal.IsValid() {
		// Setting nil: the field is being made absent, which convertValue renders as the zero
		// value. Pass the invalid value through so it is removed from ForceSendFields.
		return updateForceSendFields(owner, sf.Name, valueVal, sf)
	}
	return updateForceSendFields(owner, sf.Name, converted, sf)
}

// setMapValue sets a value in a map
func setMapValue(parentVal reflect.Value, key string, valueVal reflect.Value) error {
	kt := parentVal.Type().Key()
	if kt.Kind() != reflect.String {
		return fmt.Errorf("map key must be string, got %s", kt)
	}

	mk := reflect.ValueOf(key)
	if kt != mk.Type() {
		mk = mk.Convert(kt)
	}

	// For maps, we need to handle the value type
	vt := parentVal.Type().Elem()
	convertedValue, err := convertValue(valueVal, vt)
	if err != nil {
		return fmt.Errorf("cannot convert value for map key %q: %w", key, err)
	}

	parentVal.SetMapIndex(mk, convertedValue)
	return nil
}

// assignValue assigns valueVal to targetVal with type compatibility checking
func assignValue(targetVal, valueVal reflect.Value) error {
	if !targetVal.CanSet() {
		return errors.New("target cannot be set")
	}

	convertedValue, err := convertValue(valueVal, targetVal.Type())
	if err != nil {
		return err
	}

	targetVal.Set(convertedValue)
	return nil
}

// convertValue converts valueVal to targetType with compatibility checking
func convertValue(valueVal reflect.Value, targetType reflect.Type) (reflect.Value, error) {
	if !valueVal.IsValid() {
		// Handle nil values - return zero value for the target type
		return reflect.Zero(targetType), nil
	}

	valueType := valueVal.Type()

	// Handle scalar-to-string conversions first (before Go's built-in convertibility).
	// This is critical because Go's built-in ConvertibleTo/Convert has different behavior:
	// - Integers (int, uint8, etc.) convert to string as character codes: 42 → "*", 200 → "È"
	// - Floats and bools are not convertible to string at all and would error
	// We want semantic string representations instead: 42 → "42", true → "true", 3.14 → "3.14"
	if targetType.Kind() == reflect.String {
		switch valueType.Kind() {
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			str := strconv.FormatInt(valueVal.Int(), 10)
			return reflect.ValueOf(str), nil
		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
			str := strconv.FormatUint(valueVal.Uint(), 10)
			return reflect.ValueOf(str), nil
		case reflect.Float32, reflect.Float64:
			str := strconv.FormatFloat(valueVal.Float(), 'g', -1, 64)
			return reflect.ValueOf(str), nil
		case reflect.Bool:
			str := strconv.FormatBool(valueVal.Bool())
			return reflect.ValueOf(str), nil
		default:
			// handled below
		}
	}

	// strconv's and convertNumeric's errors include the input. A string may be sensitive, so its
	// conversion failures are reported without it.
	if valueType.Kind() == reflect.String {
		str := valueVal.String()
		switch targetType.Kind() {
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			val, err := strconv.ParseInt(str, 10, 64)
			if err != nil {
				return reflect.Value{}, fmt.Errorf("cannot parse value as %s: %w", targetType.Kind(), errors.Unwrap(err))
			}
			converted, err := convertNumeric(reflect.ValueOf(val), targetType)
			if err != nil {
				return reflect.Value{}, fmt.Errorf("value overflows %s", targetType.Kind())
			}
			return converted, nil
		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
			val, err := strconv.ParseUint(str, 10, 64)
			if err != nil {
				return reflect.Value{}, fmt.Errorf("cannot parse value as %s: %w", targetType.Kind(), errors.Unwrap(err))
			}
			converted, err := convertNumeric(reflect.ValueOf(val), targetType)
			if err != nil {
				return reflect.Value{}, fmt.Errorf("value overflows %s", targetType.Kind())
			}
			return converted, nil
		case reflect.Float32, reflect.Float64:
			val, err := strconv.ParseFloat(str, 64)
			if err != nil {
				return reflect.Value{}, fmt.Errorf("cannot parse value as %s: %w", targetType.Kind(), errors.Unwrap(err))
			}
			converted := reflect.ValueOf(val).Convert(targetType)
			return converted, nil
		case reflect.Bool:
			val, err := strconv.ParseBool(str)
			if err != nil {
				return reflect.Value{}, fmt.Errorf("cannot parse value as %s: %w", targetType.Kind(), errors.Unwrap(err))
			}
			return reflect.ValueOf(val), nil
		default:
			// handled below
		}
	}

	// Direct assignability check
	if valueType.AssignableTo(targetType) {
		return valueVal, nil
	}

	// Conversions to integer kinds must not silently truncate or wrap (see convertNumeric).
	if isNumericKind(valueType.Kind()) && isNumericKind(targetType.Kind()) {
		return convertNumeric(valueVal, targetType)
	}

	// Convertibility check (handles typedefed types)
	if valueType.ConvertibleTo(targetType) {
		return valueVal.Convert(targetType), nil
	}

	// Handle pointer types
	if targetType.Kind() == reflect.Pointer {
		elemType := targetType.Elem()
		if valueType.AssignableTo(elemType) {
			// Create a new pointer and set the value
			ptr := reflect.New(elemType)
			ptr.Elem().Set(valueVal)
			return ptr, nil
		}
		if isNumericKind(valueType.Kind()) && isNumericKind(elemType.Kind()) {
			converted, err := convertNumeric(valueVal, elemType)
			if err != nil {
				return reflect.Value{}, err
			}
			ptr := reflect.New(elemType)
			ptr.Elem().Set(converted)
			return ptr, nil
		}
		if valueType.ConvertibleTo(elemType) {
			ptr := reflect.New(elemType)
			ptr.Elem().Set(valueVal.Convert(elemType))
			return ptr, nil
		}
	}

	// Handle case where value is a pointer but target is not
	if valueType.Kind() == reflect.Pointer && !valueVal.IsNil() {
		elemVal := valueVal.Elem()
		return convertValue(elemVal, targetType)
	}

	return reflect.Value{}, fmt.Errorf("cannot convert %s to %s", valueType, targetType)
}

func isNumericKind(k reflect.Kind) bool {
	switch k {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return true
	default:
		return false
	}
}

// convertNumeric converts between numeric kinds. A conversion to an integer kind fails when
// the value is not an integer or does not fit, instead of truncating or wrapping it: both
// deploy a different number than the one referenced. A conversion to a float kind is allowed
// even when it rounds: float fields hold values such as prices and fractions, which are
// rounded to the nearest float when the YAML is parsed anyway, and the result is within one
// unit in the last place, unlike an integer truncated by up to one unit.
// libs/dyn/convert's normalizeInt warns about the non-integer case instead; its normalizeFloat
// also warns about lossy int to float conversions, which are allowed here.
func convertNumeric(valueVal reflect.Value, targetType reflect.Type) (reflect.Value, error) {
	dstKind := targetType.Kind()
	zero := reflect.New(targetType).Elem()

	switch {
	case valueVal.CanInt():
		v := valueVal.Int()
		switch {
		case zero.CanInt():
			if zero.OverflowInt(v) {
				return reflect.Value{}, fmt.Errorf("value %d overflows %s", v, dstKind)
			}
		case zero.CanUint():
			if v < 0 || zero.OverflowUint(uint64(v)) {
				return reflect.Value{}, fmt.Errorf("value %d overflows %s", v, dstKind)
			}
		default:
			// Int to float: allowed even with a loss.
		}

	case valueVal.CanUint():
		v := valueVal.Uint()
		switch {
		case zero.CanInt():
			if v > math.MaxInt64 || zero.OverflowInt(int64(v)) {
				return reflect.Value{}, fmt.Errorf("value %d overflows %s", v, dstKind)
			}
		case zero.CanUint():
			if zero.OverflowUint(v) {
				return reflect.Value{}, fmt.Errorf("value %d overflows %s", v, dstKind)
			}
		default:
			// Uint to float: allowed even with a loss.
		}

	default:
		f := valueVal.Float()
		if !zero.CanInt() && !zero.CanUint() {
			// Float to float: allowed even with a loss.
			break
		}
		if math.IsNaN(f) || f != math.Trunc(f) {
			return reflect.Value{}, fmt.Errorf("value %v is not an integer", f)
		}
		// Bounds are powers of two, so they are exact in float64.
		bits := float64(targetType.Bits())
		lo, hi := 0.0, math.Exp2(bits)
		if zero.CanInt() {
			lo, hi = -math.Exp2(bits-1), math.Exp2(bits-1)
		}
		if f < lo || f >= hi {
			return reflect.Value{}, fmt.Errorf("value %v overflows %s", f, dstKind)
		}
	}

	return valueVal.Convert(targetType), nil
}

// updateForceSendFields handles ForceSendFields when setting values:
// - If setting nil: remove field from ForceSendFields
// - If setting empty value: add field to ForceSendFields (if not already present)
// Only applies to fields with omitempty tag
func updateForceSendFields(owner reflect.Value, fieldName string, valueVal reflect.Value, structField reflect.StructField) error {
	isSettingNil := !valueVal.IsValid()
	isSettingEmptyValue := valueVal.IsValid() && isEmptyForOmitEmpty(valueVal)

	// Early return if we don't need to modify ForceSendFields
	if !isSettingNil && !isSettingEmptyValue {
		return nil
	}

	// Check if field has omitempty tag - only omitempty fields need ForceSendFields management
	jsonTag := structtag.JSONTag(structField.Tag.Get("json"))
	if !jsonTag.OmitEmpty() {
		// Non-omitempty fields don't need ForceSendFields management
		return nil
	}

	// Only the struct that declares the field tracks it.
	forceSendFieldsSlice := forceSendFields(owner)
	if !forceSendFieldsSlice.IsValid() {
		// No ForceSendFields to update
		return nil
	}

	if isSettingNil {
		// Remove from ForceSendFields
		removeFromForceSendFields(forceSendFieldsSlice, fieldName)
	} else if isSettingEmptyValue {
		// Add to ForceSendFields if not already present
		addToForceSendFields(forceSendFieldsSlice, fieldName)
	}

	return nil
}

// removeFromForceSendFields removes fieldName from the ForceSendFields slice
func removeFromForceSendFields(forceSendFieldsSlice reflect.Value, fieldName string) {
	// Get the original []string slice
	fields, _ := reflect.TypeAssert[[]string](forceSendFieldsSlice)

	// Find the index of the field to remove
	index := slices.Index(fields, fieldName)
	if index == -1 {
		return // Field not found, nothing to remove
	}

	// Remove the field using slices.Delete
	newFields := slices.Delete(fields, index, index+1)
	forceSendFieldsSlice.Set(reflect.ValueOf(newFields))
}

// addToForceSendFields adds fieldName to the ForceSendFields slice if not already present
func addToForceSendFields(forceSendFieldsSlice reflect.Value, fieldName string) {
	// Get the original []string slice
	fields, _ := reflect.TypeAssert[[]string](forceSendFieldsSlice)

	// Check if already present
	if slices.Contains(fields, fieldName) {
		return // Already present
	}

	// Add the new field
	newFields := append(fields, fieldName)
	forceSendFieldsSlice.Set(reflect.ValueOf(newFields))
}
