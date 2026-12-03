package cmdparity

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/databricks/cli/internal/clijson"
	"github.com/databricks/cli/libs/climod"
	"github.com/spf13/pflag"
)

// The deterministic values that the suite gives inputs and responses. An int64 is above 2^53,
// which a float64 can't hold, so a decoder that goes through float64 changes it.
const (
	int64Value     = int64(1)<<53 + 1
	intValue       = 42
	floatValue     = 1.25
	timestampValue = "2026-01-02T03:04:05.123456789Z"
	durationValue  = "3.500s"
	fieldMaskValue = "name,description"
)

const sdkModule = "github.com/databricks/databricks-sdk-go"

// synthesizer builds JSON values from the cli_v1 schemas, which list the fields of each message
// and the values of each enum. They don't give scalar types, so the classic SDK's Go type of
// each message gives them, and its JSON tags join the Go fields to the schema fields. cli_v1
// doesn't mark oneofs either, so climod's schema of the same message, when the command's
// method has one, says which fields are members of a oneof.
type synthesizer struct {
	schemas map[string]*clijson.SchemaJSON
	climod  map[string]*climod.Schema
}

// value returns a JSON value of type t with every field of its cli_v1 schema set, except that
// only the first member of each oneof is set, as a valid message has at most one. climodKey
// is climod's schema key of the same message, or empty when its method has none. A message
// that repeats inside its own path is left out there, so the value is finite.
func (s *synthesizer) value(t reflect.Type, climodKey string) (any, error) {
	return s.typed(t, "value", nil, climodKey, nil)
}

func (s *synthesizer) typed(t reflect.Type, name string, enum []string, climodKey string, seen []reflect.Type) (any, error) {
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t.PkgPath() {
	case sdkModule + "/common/types/time":
		return timestampValue, nil
	case sdkModule + "/common/types/duration":
		return durationValue, nil
	case sdkModule + "/common/types/fieldmask":
		return fieldMaskValue, nil
	case "encoding/json":
		if t.Name() == "RawMessage" {
			return map[string]any{"key": name + "-value"}, nil
		}
	}
	switch t.Kind() {
	case reflect.String:
		if len(enum) > 0 {
			return enum[0], nil
		}
		// The value is itself a JSON document, as some fields are and as text templates that
		// pretty-print them need.
		return strconv.Quote(name + "-value"), nil
	case reflect.Bool:
		return true, nil
	case reflect.Int64:
		return int64Value, nil
	case reflect.Int, reflect.Int32:
		return intValue, nil
	case reflect.Float64, reflect.Float32:
		return floatValue, nil
	case reflect.Interface:
		return map[string]any{"key": name + "-value"}, nil
	case reflect.Slice:
		if t.Elem().Kind() == reflect.Uint8 {
			// encoding/json writes bytes in base64.
			return base64.StdEncoding.EncodeToString([]byte(name + "-value")), nil
		}
		var out []any
		for i := range elementCount(t.Elem(), enum) {
			v, err := s.typed(t.Elem(), fmt.Sprintf("%s-%d", name, i), rotate(enum, i), climodKey, seen)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	case reflect.Map:
		if t.Key().Kind() != reflect.String {
			return nil, fmt.Errorf("%s: map key %s is not a string", name, t.Key())
		}
		out := map[string]any{}
		for i := range elementCount(t.Elem(), enum) {
			v, err := s.typed(t.Elem(), fmt.Sprintf("%s-%d", name, i), rotate(enum, i), climodKey, seen)
			if err != nil {
				return nil, err
			}
			out[fmt.Sprintf("key-%d", i)] = v
		}
		return out, nil
	case reflect.Struct:
		return s.message(t, climodKey, seen)
	default:
		return nil, fmt.Errorf("%s: unsupported type %s", name, t)
	}
}

// elementCount is the number of elements of a list or map. Two scalars show the order in which
// they are sent; one message keeps nested lists small.
func elementCount(elem reflect.Type, enum []string) int {
	if elem.Kind() == reflect.Pointer {
		elem = elem.Elem()
	}
	if elem.Kind() == reflect.Struct && !strings.HasPrefix(elem.PkgPath(), sdkModule+"/common/types/") {
		return 1
	}
	if len(enum) == 1 {
		return 1
	}
	return 2
}

func rotate(enum []string, i int) []string {
	if len(enum) == 0 {
		return nil
	}
	i %= len(enum)
	return append(slices.Clone(enum[i:]), enum[:i]...)
}

// schemaKey is the cli_v1 schema key of a classic SDK type, such as "compute.CreatePolicy".
func schemaKey(t reflect.Type) string {
	return path.Base(t.PkgPath()) + "." + t.Name()
}

func (s *synthesizer) message(t reflect.Type, climodKey string, seen []reflect.Type) (map[string]any, error) {
	if t.Name() == "" && t.NumField() == 0 {
		// A classic waiter of a method with no response holds a struct{}.
		return map[string]any{}, nil
	}
	key := schemaKey(t)
	schema, ok := s.schemas[key]
	if !ok {
		return nil, fmt.Errorf("no cli_v1 schema %s", key)
	}
	fields := jsonFields(t)
	var modular map[string]*climod.Field
	if m, ok := s.climod[climodKey]; ok {
		modular = m.Fields
	}
	seen = append(seen, t)
	out := map[string]any{}
	oneofs := map[string]bool{}
	var errs []error
	for _, name := range slices.Sorted(maps.Keys(schema.Fields)) {
		field := schema.Fields[name]
		f, ok := fields[name]
		if !ok {
			// The classic SDK can neither send nor decode a field that its type doesn't have,
			// and the Go type is what gives the field's value its type.
			continue
		}
		if slices.Contains(seen, messageType(f.Type)) {
			continue
		}
		var ref string
		if m, ok := modular[name]; ok {
			ref = m.Ref
			// A oneof member's Go path goes through its oneof field.
			if m.OneofVariant != "" {
				oneof, _, _ := strings.Cut(m.Go, ".")
				if oneofs[oneof] {
					continue
				}
				oneofs[oneof] = true
			}
		}
		var enum []string
		if e, ok := s.schemas[field.Ref]; ok {
			enum = e.Enum
		}
		v, err := s.typed(f.Type, name, enum, ref, seen)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s.%s: %w", key, name, err))
			continue
		}
		out[name] = v
	}
	return out, errors.Join(errs...)
}

// messageType returns the message that a field holds, directly or as a list or map element.
func messageType(t reflect.Type) reflect.Type {
	for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice || t.Kind() == reflect.Map {
		t = t.Elem()
	}
	return t
}

// jsonFields returns the fields of a struct by their JSON names.
func jsonFields(t reflect.Type) map[string]reflect.StructField {
	out := map[string]reflect.StructField{}
	for f := range t.Fields() {
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if f.IsExported() && name != "" && name != "-" {
			out[name] = f
		}
	}
	return out
}

// marshal encodes a synthesized value. Map keys come out sorted, so the bytes are the same on
// every run.
func marshal(v any) ([]byte, error) {
	return json.Marshal(v)
}

// fieldKinds maps a method's fields by the nameKey of their names, which matches the flag
// that cligen generates for a field.
func fieldKinds(m *clijson.MethodJSON) map[string]*clijson.FieldJSON {
	out := map[string]*clijson.FieldJSON{}
	for _, f := range m.AllFields {
		out[nameKey(f.Name)] = f
	}
	if p := m.Pagination; p != nil {
		for _, f := range []*clijson.FieldJSON{p.Offset, p.Limit, p.MaxResults} {
			if f != nil {
				out[nameKey(f.Name)] = f
			}
		}
		if p.Token != nil && p.Token.PollField != nil {
			out[nameKey(p.Token.PollField.Name)] = p.Token.PollField
		}
	}
	return out
}

// scalarArg returns the text of a deterministic valid value of a field given as a positional
// argument or a flag.
func scalarArg(name string, e *clijson.EntityJSON) string {
	switch {
	case e == nil:
		return name + "-value"
	case len(e.Enum) > 0:
		return e.Enum[0].Content
	case e.IsTimestamp:
		return timestampValue
	case e.IsDuration:
		return durationValue
	case e.IsFieldMask:
		return fieldMaskValue
	case e.IsBool:
		return "true"
	case e.IsInt64:
		return strconv.FormatInt(int64Value, 10)
	case e.IsInt:
		return strconv.Itoa(intValue)
	case e.IsFloat64:
		return strconv.FormatFloat(floatValue, 'g', -1, 64)
	}
	return name + "-value"
}

// mutuallyExclusive is the annotation in which cobra keeps a flag's mutually exclusive groups,
// each a space-separated list of flag names.
const mutuallyExclusive = "cobra_annotation_mutually_exclusive"

// flagArgs returns every flag of the command, other than --json, set to a deterministic valid
// value, in the order of the flag names. Of the flags of a mutually exclusive group, only the
// first is set.
func flagArgs(c *command) ([]string, error) {
	kinds := fieldKinds(c.method)
	var args []string
	var errs []error
	excluded := map[string]bool{}
	c.cobra.LocalNonPersistentFlags().VisitAll(func(f *pflag.Flag) {
		if f.Name == "json" || excluded[f.Name] {
			return
		}
		for _, group := range f.Annotations[mutuallyExclusive] {
			for name := range strings.FieldsSeq(group) {
				excluded[name] = name != f.Name
			}
		}
		var value string
		switch f.Value.Type() {
		case "string":
			field := kinds[nameKey(f.Name)]
			var e *clijson.EntityJSON
			if field != nil {
				e = field.Entity
			}
			value = scalarArg(f.Name, e)
		case "bool":
			value = "true"
		case "int":
			value = strconv.Itoa(intValue)
		case "int64":
			value = strconv.FormatInt(int64Value, 10)
		case "float64":
			value = strconv.FormatFloat(floatValue, 'g', -1, 64)
		case "duration":
			value = "1m30s"
		default:
			v, err := enumValue(f.Value)
			if err != nil {
				errs = append(errs, fmt.Errorf("--%s: %w", f.Name, err))
				return
			}
			value = v
		}
		args = append(args, "--"+f.Name+"="+value)
	})
	return args, errors.Join(errs...)
}

// enumValue returns the first value of a classic SDK enum flag, whose Values method lists them.
func enumValue(v pflag.Value) (string, error) {
	values := reflect.ValueOf(v).MethodByName("Values")
	if !values.IsValid() {
		return "", fmt.Errorf("flag type %s has no Values method", v.Type())
	}
	out := values.Call(nil)[0]
	if out.Len() == 0 {
		return "", fmt.Errorf("enum %s has no values", v.Type())
	}
	return fmt.Sprint(out.Index(0).Interface()), nil
}

// positionalArgs returns the command's required positional arguments. With --json, cligen
// takes only the ones in the URL when the body has required fields that JSON must give.
func positionalArgs(c *command, withJSON bool) []string {
	fields := c.method.RequiredPositionalArguments
	if withJSON && differentArgsWithJSON(c.method) {
		fields = fields[:min(len(fields), len(c.method.Request.RequiredInUrlFields))]
	}
	var args []string
	for _, f := range fields {
		args = append(args, scalarArg(f.Name, f.Entity))
	}
	return args
}

// needsJSON reports whether a command reaches the API only with --json: it must have it, or a
// required positional argument is a message, a list or a map, which cligen can't parse from
// the argument's text.
func needsJSON(m *clijson.MethodJSON) bool {
	if m.MustUseJson {
		return true
	}
	return slices.ContainsFunc(m.RequiredPositionalArguments, func(f *clijson.FieldJSON) bool {
		e := f.Entity
		return e != nil && (e.IsObject || e.IsAny || e.ArrayValue != nil || e.MapValue != nil)
	})
}

// differentArgsWithJSON mirrors $hasDifferentArgsWithJsonFlag in cligen's service template.
func differentArgsWithJSON(m *clijson.MethodJSON) bool {
	request := m.Request
	if m.RequestBodyField != nil {
		request = m.RequestBodyField.Entity
	}
	if request == nil || m.Request == nil {
		return false
	}
	onlyInURL := !m.IsLegacyEmptyRequest && len(m.RequiredPositionalArguments) == len(m.Request.RequiredInUrlFields)
	return !onlyInURL && m.CanUseJson && request.HasRequiredRequestBodyFields
}
