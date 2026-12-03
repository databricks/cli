package sdkgoparity

import (
	"encoding/json"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/databricks/databricks-sdk-go/common/types/duration"
	"github.com/databricks/databricks-sdk-go/common/types/fieldmask"
	sdktime "github.com/databricks/databricks-sdk-go/common/types/time"
)

// The values the synthesized input gives each kind of field. Strings carry a space, so that
// the path and query show how each SDK escapes it.
const (
	// int64Value is 2^53 + 1, which a float64 can't hold.
	int64Value     = 9007199254740993
	intValue       = 7
	floatValue     = 1.5
	timestampValue = "2026-12-02T10:20:30.123456789Z"
	durationValue  = "3.5s"
	bytesValue     = "aGVsbG8="
)

var (
	timeType      = reflect.TypeFor[sdktime.Time]()
	durationType  = reflect.TypeFor[duration.Duration]()
	fieldMaskType = reflect.TypeFor[fieldmask.FieldMask]()
	rawJSONType   = reflect.TypeFor[json.RawMessage]()
)

// maxDepth bounds how deep the synthesized value nests messages.
const maxDepth = 12

// synthesizer builds a JSON value that sets every field of a classic type. It reads climod's
// schema of the same message for hints: the format of a classic string that sdk-go types as
// a timestamp, a duration or an enum. With union set, it also sets the fields that only
// the sdk-go schema has.
type synthesizer struct {
	mod   *climodSpec
	union bool
	// fieldMask is the value of a field mask, which sdk-go checks against the fields of the
	// message that it masks.
	fieldMask string
}

// fieldMaskValue returns the value of a field mask field.
func (s *synthesizer) fieldMaskValue() string {
	if s.fieldMask == "" {
		return "*"
	}
	return s.fieldMask
}

// fieldMaskFor returns a field mask that names every top-level field of the message root,
// as an update of every field does.
func (s *synthesizer) fieldMaskFor(root string) string {
	schema := s.mod.Schemas[root]
	if schema == nil {
		return ""
	}
	var paths []string
	for _, name := range sortedKeys(schema.Fields) {
		if schema.Fields[name].Type != "field_mask" {
			paths = append(paths, name)
		}
	}
	return strings.Join(paths, ",")
}

// maskRoots returns the messages that a field mask of request can name the fields of: the
// request itself and each message it holds.
func (s *synthesizer) maskRoots(request string) []string {
	roots := []string{request}
	if schema := s.mod.Schemas[request]; schema != nil {
		for _, name := range sortedKeys(schema.Fields) {
			if f := schema.Fields[name]; f.Type == "object" && f.Ref != "" {
				roots = append(roots, f.Ref)
			}
		}
	}
	return roots
}

// oneofGroupPaths returns the field mask paths that name a oneof of a message field of root,
// such as "spec.expiration", which some APIs require in update_mask.
func (s *synthesizer) oneofGroupPaths(root string) []string {
	schema := s.mod.Schemas[root]
	if schema == nil {
		return nil
	}
	var paths []string
	for _, name := range sortedKeys(schema.Fields) {
		// A field mask path can't go through a list or a map.
		if schema.Fields[name].Type != "object" {
			continue
		}
		child := s.mod.Schemas[schema.Fields[name].Ref]
		if child == nil {
			continue
		}
		groups := map[string]bool{}
		for _, f := range child.Fields {
			if f.OneofVariant != "" {
				group, _, _ := strings.Cut(f.Go, ".")
				groups[snakeCase(group)] = true
			}
		}
		for _, group := range sortedKeys(groups) {
			paths = append(paths, name+"."+group)
		}
	}
	return paths
}

// snakeCase turns a Go name such as "SourceType" into its proto name, "source_type".
func snakeCase(name string) string {
	var b strings.Builder
	for i, r := range name {
		if unicode.IsUpper(r) {
			if i > 0 {
				b.WriteByte('_')
			}
			r = unicode.ToLower(r)
		}
		b.WriteRune(r)
	}
	return b.String()
}

// fieldMaskFields returns the JSON names of the top-level field mask fields of a request.
func (s *synthesizer) fieldMaskFields(schemaKey string) []string {
	schema := s.mod.Schemas[schemaKey]
	if schema == nil {
		return nil
	}
	var names []string
	for _, name := range sortedKeys(schema.Fields) {
		if schema.Fields[name].Type == "field_mask" {
			names = append(names, name)
		}
	}
	return names
}

func (s *synthesizer) schemaField(schemaKey, name string) *climodField {
	if schema := s.mod.Schemas[schemaKey]; schema != nil {
		return schema.Fields[name]
	}
	return nil
}

// jsonName returns the name that encoding/json gives field f, or "" when it skips f.
func jsonName(f reflect.StructField) string {
	if !f.IsExported() || f.Anonymous || f.Name == "ForceSendFields" {
		return ""
	}
	name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
	if name == "-" {
		return ""
	}
	if name == "" {
		return f.Name
	}
	return name
}

// value returns the synthesized value of type t, the classic type of a field named name.
// It returns false for a message already on the stack, which the value leaves out.
func (s *synthesizer) value(t reflect.Type, hint *climodField, name string, stack []reflect.Type) (any, bool) {
	if len(stack) > maxDepth {
		return nil, false
	}
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t {
	case timeType:
		return timestampValue, true
	case durationType:
		return durationValue, true
	case fieldMaskType:
		return s.fieldMaskValue(), true
	case rawJSONType:
		return map[string]any{"any_key": "any value"}, true
	}
	itemHint := hint
	if hint != nil && (hint.Type == "array" || hint.Type == "map") {
		itemHint = &climodField{Type: hint.Items, Int64: hint.Int64, Ref: hint.Ref, Enum: hint.Enum}
	}
	switch t.Kind() { //nolint:exhaustive // The classic SDK's types use no other kind.
	case reflect.Struct:
		if slices.Contains(stack, t) {
			return nil, false
		}
		ref := ""
		if hint != nil {
			ref = hint.Ref
		}
		return s.message(t, ref, append(stack, t)), true
	case reflect.Slice:
		if t.Elem().Kind() == reflect.Uint8 {
			return bytesValue, true
		}
		item, ok := s.value(t.Elem(), itemHint, name, stack)
		if !ok {
			return nil, false
		}
		return []any{item}, true
	case reflect.Map:
		item, ok := s.value(t.Elem(), itemHint, name, stack)
		if !ok {
			return nil, false
		}
		return map[string]any{"key": item}, true
	case reflect.Interface:
		return map[string]any{"any_key": "any value"}, true
	case reflect.Bool:
		return true, true
	case reflect.Int64:
		return int64Value, true
	case reflect.Int, reflect.Int32, reflect.Int16, reflect.Int8, reflect.Uint, reflect.Uint32, reflect.Uint64:
		return intValue, true
	case reflect.Float32, reflect.Float64:
		return floatValue, true
	case reflect.String:
		if v, ok := classicEnumValue(t); ok {
			return v, true
		}
		return s.stringValue(hint, name), true
	}
	return nil, false
}

// classicEnumValue returns the first value of a classic enum, whose pointer type has a
// Values method.
func classicEnumValue(t reflect.Type) (string, bool) {
	m, ok := reflect.PointerTo(t).MethodByName("Values")
	if !ok || m.Type.NumIn() != 1 || m.Type.NumOut() != 1 {
		return "", false
	}
	values := reflect.New(t).Method(m.Index).Call(nil)[0]
	if values.Kind() != reflect.Slice || values.Len() == 0 {
		return "", false
	}
	return values.Index(0).String(), true
}

// stringValue is the value of a string field, in the format that sdk-go's type of the field
// reads when it is not a plain string.
func (s *synthesizer) stringValue(hint *climodField, name string) any {
	if hint != nil {
		switch hint.Type {
		case "timestamp":
			return timestampValue
		case "duration":
			return durationValue
		case "field_mask":
			return s.fieldMaskValue()
		case "bytes":
			return bytesValue
		case "integer":
			return strconv.Itoa(int64Value)
		}
		if enum := s.mod.Enums[hint.Enum]; enum != nil && len(enum.Values) > 0 {
			return enum.Values[0].Wire
		}
	}
	return name + " value"
}

// message returns the value of a classic message type t, whose climod schema is schemaKey.
func (s *synthesizer) message(t reflect.Type, schemaKey string, stack []reflect.Type) map[string]any {
	obj := map[string]any{}
	for f := range t.Fields() {
		name := jsonName(f)
		if name == "" {
			continue
		}
		if v, ok := s.value(f.Type, s.schemaField(schemaKey, name), name, stack); ok {
			obj[name] = v
		}
	}
	if s.union {
		s.addSchemaOnly(obj, schemaKey, nil)
	}
	return obj
}

// addSchemaOnly sets the fields of schemaKey that obj doesn't have.
func (s *synthesizer) addSchemaOnly(obj map[string]any, schemaKey string, stack []string) {
	schema := s.mod.Schemas[schemaKey]
	if schema == nil {
		return
	}
	for name, f := range schema.Fields {
		if _, ok := obj[name]; ok {
			continue
		}
		if v, ok := s.schemaValue(f, f.Type, name, append(stack, schemaKey)); ok {
			obj[name] = v
		}
	}
}

// schemaValue returns the value of a field that only sdk-go's schema has, from its JSON type.
func (s *synthesizer) schemaValue(f *climodField, typ, name string, stack []string) (any, bool) {
	if len(stack) > maxDepth {
		return nil, false
	}
	switch typ {
	case "array", "map":
		item, ok := s.schemaValue(f, f.Items, name, stack)
		if !ok {
			return nil, false
		}
		if typ == "array" {
			return []any{item}, true
		}
		return map[string]any{"key": item}, true
	case "object":
		if f.Ref == "" {
			return map[string]any{"any_key": "any value"}, true
		}
		if slices.Contains(stack, f.Ref) {
			return nil, false
		}
		obj := map[string]any{}
		s.addSchemaOnly(obj, f.Ref, stack)
		return obj, true
	case "any":
		return map[string]any{"any_key": "any value"}, true
	case "integer":
		if f.Int64 {
			return int64Value, true
		}
		return intValue, true
	case "number":
		return floatValue, true
	case "boolean":
		return true, true
	}
	return s.stringValue(&climodField{Type: typ, Enum: f.Enum}, name), true
}

// requestInput is the synthesized input of one method: one JSON value that both SDKs decode,
// and where the classic request keeps the fields that its JSON leaves out.
type requestInput struct {
	value map[string]any
	// classicFields maps each classic field that encoding/json skips, a path or query
	// parameter, to the JSON path of its value in value.
	classicFields map[string][]string
	// unmatched lists the classic path fields that no sdk-go path parameter matches.
	unmatched []string
}

// normalizeName folds a Go or JSON name so that "FullNameArg", "full_name" and "fullName"
// compare equal.
func normalizeName(name string) string {
	name = strings.ToLower(strings.NewReplacer("_", "", ".", "").Replace(name))
	return strings.TrimSuffix(name, "arg")
}

// pathParamNames returns the names of the parameters of a path template, in order.
func pathParamNames(template string) []string {
	var names []string
	for _, match := range pathParamPattern.FindAllString(template, -1) {
		name, _, _ := strings.Cut(strings.Trim(match, "{}"), "=")
		names = append(names, name)
	}
	return names
}

// request synthesizes the input of a classic request type t for the sdk-go method m. The
// classic path fields are named after cli_v1's path parameters, v1Params, which can be named
// differently from sdk-go's: the join key pairs them by position.
func (s *synthesizer) request(t reflect.Type, m *climodMethod, v1Params []string) *requestInput {
	in := &requestInput{value: map[string]any{}, classicFields: map[string][]string{}}
	stack := []reflect.Type{t}
	for f := range t.Fields() {
		if !f.IsExported() || f.Anonymous || f.Name == "ForceSendFields" {
			continue
		}
		if name := jsonName(f); name != "" {
			if v, ok := s.value(f.Type, s.schemaField(m.Request, name), name, stack); ok {
				in.value[name] = v
			}
			continue
		}
		if f.Tag.Get("header") != "" {
			continue
		}
		urlName, _, _ := strings.Cut(f.Tag.Get("url"), ",")
		if urlName != "" && urlName != "-" {
			if v, ok := s.value(f.Type, s.schemaField(m.Request, urlName), urlName, stack); ok {
				in.value[urlName] = v
				in.classicFields[f.Name] = []string{urlName}
			}
			continue
		}
		param := matchPathParam(f.Name, v1Params, m.PathParams)
		if param == "" {
			in.unmatched = append(in.unmatched, f.Name)
			continue
		}
		jsonPath := strings.Split(param, ".")
		v := any(pathValue(param, m.Path))
		if f.Type.Kind() != reflect.String {
			v, _ = s.value(f.Type, nil, param, stack)
		}
		setPath(in.value, jsonPath, v)
		in.classicFields[f.Name] = jsonPath
	}
	slices.Sort(in.unmatched)
	return in
}

// matchPathParam returns the sdk-go path parameter, a JSON path such as "branch.name", that
// the classic path field goName binds.
func matchPathParam(goName string, v1Params, params []string) string {
	want := normalizeName(goName)
	if len(v1Params) == len(params) {
		for i, name := range v1Params {
			if normalizeName(name) == want {
				return params[i]
			}
		}
	}
	for _, param := range params {
		if normalizeName(param) == want {
			return param
		}
	}
	for _, param := range params {
		parts := strings.Split(param, ".")
		if normalizeName(parts[len(parts)-1]) == want {
			return param
		}
	}
	return ""
}

// pathValue returns the value of path parameter param, which matches its segment pattern in
// the sdk-go path template, such as "projects/seg value/branches/seg value" for
// {name=projects/*/branches/*}.
func pathValue(param, template string) string {
	for _, match := range pathParamPattern.FindAllStringSubmatch(template, -1) {
		name, pattern, _ := strings.Cut(strings.Trim(match[0], "{}"), "=")
		if name != param || pattern == "" {
			continue
		}
		return strings.NewReplacer("**", "seg value/seg value", "*", "seg value").Replace(pattern)
	}
	parts := strings.Split(param, ".")
	return parts[len(parts)-1] + " value"
}

// setPath sets the value at a JSON path of obj, adding the objects on the way.
func setPath(obj map[string]any, path []string, v any) {
	for _, key := range path[:len(path)-1] {
		next, ok := obj[key].(map[string]any)
		if !ok {
			next = map[string]any{}
			obj[key] = next
		}
		obj = next
	}
	obj[path[len(path)-1]] = v
}

// getPath returns the value at a JSON path of obj.
func getPath(obj map[string]any, path []string) (any, bool) {
	var v any = obj
	for _, key := range path {
		m, ok := v.(map[string]any)
		if !ok {
			return nil, false
		}
		if v, ok = m[key]; !ok {
			return nil, false
		}
	}
	return v, true
}

// keepFirstOneofMember removes from v every member of a oneof but the first in JSON-name
// order, in each message that schemaKey's schema reaches. It reports whether it removed one.
func (s *synthesizer) keepFirstOneofMember(v any, schemaKey string, stack []string) bool {
	schema := s.mod.Schemas[schemaKey]
	if schema == nil || len(stack) > maxDepth {
		return false
	}
	obj, ok := v.(map[string]any)
	if !ok {
		return false
	}
	removed := false
	members := map[string][]string{}
	for name, f := range schema.Fields {
		if f.OneofVariant == "" {
			continue
		}
		if _, ok := obj[name]; ok {
			oneof, _, _ := strings.Cut(f.Go, ".")
			members[oneof] = append(members[oneof], name)
		}
	}
	for _, names := range members {
		slices.Sort(names)
		for _, name := range names[1:] {
			delete(obj, name)
			removed = true
		}
	}
	for name, child := range obj {
		f := schema.Fields[name]
		if f == nil || f.Ref == "" {
			continue
		}
		next := append(stack, schemaKey)
		switch child := child.(type) {
		case map[string]any:
			if f.Type == "map" {
				for _, item := range child {
					removed = s.keepFirstOneofMember(item, f.Ref, next) || removed
				}
			} else {
				removed = s.keepFirstOneofMember(child, f.Ref, next) || removed
			}
		case []any:
			for _, item := range child {
				removed = s.keepFirstOneofMember(item, f.Ref, next) || removed
			}
		}
	}
	return removed
}
