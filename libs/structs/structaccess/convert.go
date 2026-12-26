package structaccess

import (
	"encoding/json"
	"fmt"
	"reflect"
)

// DecodeJSONAs converts value, as decoded from JSON into any (map[string]any, []any, json.Number,
// ...), into type t with a JSON round trip, so it can be set on or compared with a field of type t.
func DecodeJSONAs(t reflect.Type, value any) (any, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	decoded := reflect.New(t)
	if err := json.Unmarshal(raw, decoded.Interface()); err != nil {
		return nil, err
	}
	return decoded.Elem().Interface(), nil
}

func ConvertToString(value any) (string, error) {
	originalValue := value

	// Handle pointers by dereferencing them first
	rv := reflect.ValueOf(value)
	if rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return "", nil
		}
		value = rv.Elem().Interface()
	}

	// Use the same conversion logic as convertValue for consistency
	valueVal := reflect.ValueOf(value)
	stringType := reflect.TypeFor[string]()

	convertedValue, err := convertValue(valueVal, stringType)
	if err != nil {
		return "", fmt.Errorf("unsupported type for string conversion: %T", originalValue)
	}

	return convertedValue.String(), nil
}
