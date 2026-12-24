package rt

import (
	"encoding/json"
	"strings"
)

// IsKind is is_kind(x, kind) for a value of any type: the kinds a decoded value takes (string, bool,
// int, float, map, list). An absent value has no kind.
func IsKind[T any](x Opt[T], kind string) bool {
	if !x.Ok {
		return false
	}
	switch any(x.V).(type) {
	case string:
		return kind == "string"
	case bool:
		return kind == "bool"
	case int64, int:
		return kind == "int"
	case float64:
		return kind == "float"
	case map[string]any:
		return kind == "map"
	case []any:
		return kind == "list"
	}
	return false
}

// ToJSON is to_json(x): the value as JSON, with the map keys sorted (encoding/json). An absent or
// unencodable value is absent.
func ToJSON[T any](x Opt[T]) Opt[string] {
	if !x.Ok {
		return Opt[string]{}
	}
	s, err := MarshalJSON(x.V)
	if err != nil {
		return Opt[string]{}
	}
	return Some(s)
}

// MarshalJSON is the JSON of to_json: "<", ">" and "&" are written as they are, so that a text is
// what Go's %q prints, which is what the messages use it for.
func MarshalJSON(v any) (string, error) {
	var sb strings.Builder
	enc := json.NewEncoder(&sb)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	return strings.TrimSuffix(sb.String(), "\n"), nil
}
