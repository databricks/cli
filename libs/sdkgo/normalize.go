package sdkgo

import (
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"

	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
)

// normalizeMessage is the classic --json normalization (convert.Normalize) for a
// message of sdk-go, whose structs have no JSON tags: it walks the message by schema in
// m and gives the same conversions and diagnostics. It returns the value that
// encoding/json encodes as the message, and false if src can't be one. The text of a
// bytes field with a Base64 decoder becomes the canonical base64 of its bytes
// (canonicalBase64).
func normalizeMessage(m *Mapping, schema string, source *jsonSource, src *jsonValue) (any, bool, diag.Diagnostics) {
	n := normalizer{mapping: m, source: source}
	out, ok := n.object(schema, src)
	return out, ok, n.diags
}

type normalizer struct {
	mapping *Mapping
	source  *jsonSource

	// path is the path of the value that the walk is at.
	path  []pathStep
	diags diag.Diagnostics
}

// pathStep is a key of an object or a map, or an index of an array if the key is empty.
type pathStep struct {
	key   string
	index int
}

// diagPaths returns the walk's path as the Paths of a diagnostic.
func (n *normalizer) diagPaths() []*structpath.PathNode {
	var node *structpath.PathNode
	for _, step := range n.path {
		if step.key != "" {
			node = structpath.NewStringKey(node, step.key)
		} else {
			node = structpath.NewIndex(node, step.index)
		}
	}
	return []*structpath.PathNode{node}
}

func (n *normalizer) pathString() string {
	var sb strings.Builder
	for i, step := range n.path {
		if step.key == "" {
			fmt.Fprintf(&sb, "[%d]", step.index)
			continue
		}
		if i > 0 {
			sb.WriteByte('.')
		}
		sb.WriteString(step.key)
	}
	return sb.String()
}

func (n *normalizer) warn(offset int64, summary string) {
	n.diags = append(n.diags, diag.Diagnostic{
		Severity:  diag.Warning,
		Summary:   summary,
		Locations: []diag.Location{n.source.location(offset)},
		Paths:     n.diagPaths(),
	})
}

func (n *normalizer) errorf(format string, args ...any) {
	n.diags = n.diags.Extend(diag.Errorf(format, args...))
}

// mismatch warns that src isn't of the expected kind and drops it.
func (n *normalizer) mismatch(expected jsonKind, src *jsonValue) (any, bool) {
	n.warn(src.offset, fmt.Sprintf("expected %s, found %s", expected, src.kind))
	return nil, false
}

// null warns that a scalar is null and drops it.
func (n *normalizer) null(expected jsonKind, src *jsonValue) (any, bool) {
	n.warn(src.offset, fmt.Sprintf("expected a %s value, found null", expected))
	return nil, false
}

// notContainer handles a value that isn't the object or array that its type needs. A
// null and a string that is one ${...} reference pass through.
func (n *normalizer) notContainer(expected jsonKind, src *jsonValue) (any, bool) {
	switch {
	case src.kind == jsonNil:
		return nil, true
	case src.kind == jsonString && structpath.IsPureReference(src.str):
		return src.str, true
	}
	return n.mismatch(expected, src)
}

func (n *normalizer) field(f *Field, src *jsonValue) (any, bool) {
	switch f.Type {
	case JSONTypeArray:
		return n.array(f.Items, f.Ref, src)
	case JSONTypeMap:
		return n.dict(f.Items, f.Ref, src)
	default:
		return n.value(f.Type, f.Ref, src)
	}
}

// value normalizes a value that is not an array or a map, where ref is the Schemas key
// of an object.
func (n *normalizer) value(typ JSONType, ref string, src *jsonValue) (any, bool) {
	switch typ {
	case JSONTypeObject:
		// An object without a schema is a Struct, a map of any JSON values.
		if ref == "" {
			return n.dict(JSONTypeAny, "", src)
		}
		return n.object(ref, src)
	// An enum is a string, and so are the well-known types and bytes.
	case JSONTypeString, JSONTypeTimestamp, JSONTypeDuration, JSONTypeFieldMask, JSONTypeBytes:
		return n.string(src)
	case JSONTypeBoolean:
		return n.bool(src)
	case JSONTypeInteger:
		return n.int(src)
	case JSONTypeNumber:
		return n.float(src)
	case JSONTypeAny:
		return src.any(), true
	default:
		n.errorf("unsupported climod type %q at %s", typ, n.pathString())
		return nil, false
	}
}

func (n *normalizer) object(schema string, src *jsonValue) (any, bool) {
	s, ok := n.mapping.Schemas[schema]
	if !ok {
		n.errorf("climod mapping has no schema %q", schema)
		return nil, false
	}
	if src.kind != jsonMap {
		return n.notContainer(jsonMap, src)
	}

	out := make(map[string]any, len(src.elems))
	for i := range src.elems {
		elem := &src.elems[i]
		f, ok := s.Fields[elem.name]
		if !ok {
			n.unknownField(s, elem)
			continue
		}
		n.path = append(n.path, pathStep{key: elem.name})
		v, ok := n.field(f, &elem.value)
		if text, isText := v.(string); ok && isText && f.Base64 != nil {
			v, ok = n.canonicalBase64(f.Base64, text, &elem.value)
		}
		n.path = n.path[:len(n.path)-1]
		// Skip the field if it cannot be normalized.
		if ok {
			out[elem.name] = v
		}
	}
	return out, true
}

// unknownField warns with the texts of unknownFieldWarning in libs/dyn/convert. Keep them
// in sync; TestNormalizeMessageMatchesClassic compares the two.
func (n *normalizer) unknownField(s *Schema, elem *jsonField) {
	d := diag.Diagnostic{
		Severity:  diag.Warning,
		Summary:   "unknown field: " + elem.name,
		Locations: []diag.Location{n.source.location(elem.offset)},
		Paths:     n.diagPaths(),
	}
	if _, hasValueFrom := s.Fields["value_from"]; hasValueFrom && elem.name == "valueFrom" {
		d.Summary = "Use 'value_from' instead of 'valueFrom'"
		d.Detail = "The field 'valueFrom' should be 'value_from' (snake_case). The 'valueFrom' field will be ignored."
	}
	n.diags = append(n.diags, d)
}

// canonicalBase64 returns the canonical base64 of the bytes that decode takes from text,
// the text of the bytes field src, which sdk-go's UnmarshalJSON decodes back to them.
// The classic command sends the text as the user gives it, and decode takes the text
// that the field's server takes, so the server decodes the same bytes from either
// request. It fails on text that decode refuses. An empty field stays empty, which
// sdk-go sends as "", as the classic command does; the command refuses an empty required
// one (RequiredBytes in cligen).
func (n *normalizer) canonicalBase64(
	decode func(string) ([]byte, error), text string, src *jsonValue,
) (any, bool) {
	b, err := decode(text)
	if err != nil {
		n.diags = append(n.diags, diag.Diagnostic{
			Severity:  diag.Error,
			Summary:   fmt.Sprintf("invalid %s: %s", n.pathString(), err),
			Locations: []diag.Location{n.source.location(src.offset)},
			Paths:     n.diagPaths(),
		})
		return nil, false
	}
	return base64.StdEncoding.EncodeToString(b), true
}

// dict normalizes a map, where items and ref give the type of its values.
func (n *normalizer) dict(items JSONType, ref string, src *jsonValue) (any, bool) {
	if src.kind != jsonMap {
		return n.notContainer(jsonMap, src)
	}

	out := make(map[string]any, len(src.elems))
	for i := range src.elems {
		elem := &src.elems[i]
		n.path = append(n.path, pathStep{key: elem.name})
		v, ok := n.value(items, ref, &elem.value)
		n.path = n.path[:len(n.path)-1]
		// Skip the value if it cannot be normalized.
		if ok {
			out[elem.name] = v
		}
	}
	return out, true
}

// array normalizes an array, where items and ref give the type of its elements.
func (n *normalizer) array(items JSONType, ref string, src *jsonValue) (any, bool) {
	if src.kind != jsonSequence {
		return n.notContainer(jsonSequence, src)
	}

	out := make([]any, 0, len(src.elems))
	for i := range src.elems {
		// The index is the element's index as written, as in convert.Normalize.
		n.path = append(n.path, pathStep{index: i})
		v, ok := n.value(items, ref, &src.elems[i].value)
		n.path = n.path[:len(n.path)-1]
		// Skip the element if it cannot be normalized.
		if ok {
			out = append(out, v)
		}
	}
	return out, true
}

func (n *normalizer) string(src *jsonValue) (any, bool) {
	switch src.kind {
	case jsonString:
		return src.str, true
	case jsonBool:
		return strconv.FormatBool(src.bool()), true
	case jsonInt:
		return strconv.FormatInt(src.int(), 10), true
	case jsonFloat:
		return strconv.FormatFloat(src.float(), 'f', -1, 64), true
	case jsonNil:
		return n.null(jsonString, src)
	default:
		return n.mismatch(jsonString, src)
	}
}

func (n *normalizer) bool(src *jsonValue) (any, bool) {
	switch src.kind {
	case jsonBool:
		return src.bool(), true
	case jsonString:
		// See https://yaml.org/type/bool.html.
		switch src.str {
		case "true", "True", "TRUE", "y", "Y", "yes", "Yes", "YES", "on", "On", "ON":
			return true, true
		case "false", "False", "FALSE", "n", "N", "no", "No", "NO", "off", "Off", "OFF":
			return false, true
		}
		if structpath.IsPureReference(src.str) {
			return src.str, true
		}
		return n.mismatch(jsonBool, src)
	case jsonNil:
		return n.null(jsonBool, src)
	default:
		return n.mismatch(jsonBool, src)
	}
}

func (n *normalizer) int(src *jsonValue) (any, bool) {
	switch src.kind {
	case jsonInt:
		return src.int(), true
	case jsonFloat:
		out := int64(src.float())
		if src.float() != float64(out) {
			n.warn(src.offset, fmt.Sprintf(`cannot accurately represent "%g" as integer due to precision loss`, src.float()))
			return nil, false
		}
		return out, true
	case jsonString:
		out, err := strconv.ParseInt(src.str, 10, 64)
		if err == nil {
			return out, true
		}
		if structpath.IsPureReference(src.str) {
			return src.str, true
		}
		n.warn(src.offset, fmt.Sprintf("cannot parse %q as an integer", src.str))
		return nil, false
	case jsonNil:
		return n.null(jsonInt, src)
	default:
		return n.mismatch(jsonInt, src)
	}
}

func (n *normalizer) float(src *jsonValue) (any, bool) {
	switch src.kind {
	case jsonFloat:
		return src.float(), true
	case jsonInt:
		out := float64(src.int())
		if src.int() != int64(out) {
			n.warn(src.offset, fmt.Sprintf(`cannot accurately represent "%d" as floating point number due to precision loss`, src.int()))
			return nil, false
		}
		return out, true
	case jsonString:
		out, err := strconv.ParseFloat(src.str, 64)
		if err == nil {
			return out, true
		}
		if structpath.IsPureReference(src.str) {
			return src.str, true
		}
		n.warn(src.offset, fmt.Sprintf("cannot parse %q as a floating point number", src.str))
		return nil, false
	case jsonNil:
		return n.null(jsonFloat, src)
	default:
		return n.mismatch(jsonFloat, src)
	}
}
