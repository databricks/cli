package main

import (
	"fmt"
	"path"
	"reflect"
	"slices"
	"strings"

	sdkduration "github.com/databricks/databricks-sdk-go/common/types/duration"
	sdkfieldmask "github.com/databricks/databricks-sdk-go/common/types/fieldmask"
	sdktime "github.com/databricks/databricks-sdk-go/common/types/time"

	"github.com/databricks/cli/libs/structs/structinfo"
	"github.com/databricks/cli/libs/structs/structtag"
)

// Kind is the shape of a field the generated code decodes and merges.
type Kind int

const (
	KString Kind = iota
	KBool
	KInt
	KFloat
	KAny
	KObj  // a struct, by value or pointer
	KList // a slice of KString or KObj
	KMap  // a map[string] of KString or KObj
	// KText is a struct of the SDK that is one string in JSON and in a file: a duration, a time, a
	// field mask. The field holds the parsed value; a reference is pending text in its meta.
	KText
)

// textTypes are the SDK types of kind KText: the ones with their own JSON marshaling, which the old
// pipeline reads and writes as strings (libs/dyn/convert/sdk_native_types.go).
var textTypes = []reflect.Type{
	reflect.TypeFor[sdkduration.Duration](),
	reflect.TypeFor[sdktime.Time](),
	reflect.TypeFor[sdkfieldmask.FieldMask](),
}

// Field is one decoded field of a unit: a JSON key that is in the slice.
type Field struct {
	JSON   string
	Name   string // Go name of the field, promoted from an embedded struct when Access has a dot
	Access string // selector from the unit value, e.g. "JobSettings.Name"
	Kind   Kind
	Ptr    bool   // pointer to a scalar or a struct
	GoType string // the Go type of the field, e.g. "*jobs.QueueSettings"
	Elem   *Field // for KList and KMap: the element
	// KeyType is the Go type of a map's keys: "string", or a named string type of the package.
	KeyType string
	Unit    *Unit  // for KObj, and for an element of KList or KMap that is an object
	Class   string // merge class of a KList: "", "set" or "keyed(k)" (k is a Go field name in Key)
	Key     string // for keyed(k): the Go field name of the key
	Num     int    // index in the unit's F array
	Base    string // Go type of the scalar before any named type, e.g. "string" for Mode
	// OmitEmpty is the field's JSON tag. ForceSend is the access of the ForceSendFields list of the
	// struct that declares the field ("" when it has none): an empty value of an omitempty field is
	// kept in the JSON only when it is listed there (libs/structs/structaccess, updateForceSendFields).
	OmitEmpty bool
	ForceSend string
	// Internal and ReadOnly are the options of the field's bundle tag (libs/structs/structtag): a
	// field the CLI sets itself, and one the configuration does not set.
	Internal bool
	ReadOnly bool
	// Enum is the values of a string type that lists them (structinfo: a Values method), nil for
	// any other type.
	Enum []string
}

// plain reports whether a value holds no object: a scalar, or a list or map of plain values. Plain
// values are decoded by helpers that record the meta of the field only, not of each element.
func (f *Field) plain() bool {
	switch f.Kind {
	case KString, KBool, KInt, KFloat, KAny, KText:
		return true
	case KList, KMap:
		return f.Elem.plain()
	default:
		// other kinds need no action here
	}
	return false
}

// Unit is a struct type the generator emits a merge and a meta for.
type Unit struct {
	Name   string // qualified, e.g. "resources.Job"
	Ident  string // identifier base, e.g. "Job"
	GoType string // the type expression, e.g. "resources.Job"
	Fields []*Field
	Known  map[string]bool // every JSON key of the struct, flattened, decoded or not
	typ    reflect.Type
	path   string
}

// Schema is the typed model of the config types, built at generate time from reflection.
type Schema struct {
	Units   map[string]*Unit
	Order   []*Unit
	Aliases map[string]string // package path -> import alias
	used    map[string]string // alias -> package path
}

// NewSchema builds the model from the root type.
func NewSchema(root reflect.Type) (*Schema, error) {
	s := &Schema{Units: map[string]*Unit{}, Aliases: map[string]string{}, used: map[string]string{}}
	if _, err := s.unit(root, ""); err != nil {
		return nil, err
	}
	return s, nil
}

// qualName is alias.Name for a named struct, enum or other named type.
func (s *Schema) qualName(t reflect.Type) (string, error) {
	if t.Name() == "" {
		return "", fmt.Errorf("anonymous type %s is not supported", t)
	}
	if t.PkgPath() == "" {
		return t.Name(), nil
	}
	alias, ok := s.Aliases[t.PkgPath()]
	if !ok {
		alias = path.Base(t.PkgPath())
		// Two packages with the same last element get distinct aliases.
		base := alias
		for i := 2; ; i++ {
			if owner, taken := s.used[alias]; !taken || owner == t.PkgPath() {
				break
			}
			alias = fmt.Sprintf("%s%d", base, i)
		}
		s.Aliases[t.PkgPath()] = alias
		s.used[alias] = t.PkgPath()
	}
	return alias + "." + t.Name(), nil
}

// goType is the Go type expression of t.
func (s *Schema) goType(t reflect.Type) (string, error) {
	switch t.Kind() {
	case reflect.Pointer:
		e, err := s.goType(t.Elem())
		return "*" + e, err
	case reflect.Slice:
		e, err := s.goType(t.Elem())
		return "[]" + e, err
	case reflect.Map:
		k, err := s.goType(t.Key())
		if err != nil {
			return "", err
		}
		e, err := s.goType(t.Elem())
		return "map[" + k + "]" + e, err
	case reflect.Interface:
		return "any", nil
	default:
		// other kinds need no action here
	}
	if t.PkgPath() == "" {
		return t.Name(), nil
	}
	return s.qualName(t)
}

// unit returns the unit for a struct type, building it once.
func (s *Schema) unit(t reflect.Type, from string) (*Unit, error) {
	name, err := s.qualName(t)
	if err != nil {
		return nil, err
	}
	if u, ok := s.Units[name]; ok {
		return u, nil
	}
	u := &Unit{Name: name, Ident: t.Name(), GoType: name, Known: map[string]bool{}, typ: t, path: from}
	if strings.Contains(name, ".") {
		u.Ident = name[strings.Index(name, ".")+1:]
	}
	s.Units[name] = u
	if err := s.flatten(u, t, "", 0, jsonDepths(t, 0, map[string]int{}), from); err != nil {
		return nil, err
	}
	for _, f := range u.Fields {
		if f.Kind == KObj && f.Unit == nil {
			return nil, fmt.Errorf("%s.%s: object without unit", name, f.JSON)
		}
	}
	s.Order = append(s.Order, u)
	return u, nil
}

// embeddedStruct is the struct an embedded field holds: its type, or the type a pointer points to
// (config.User embeds *iam.User). The generated accessors read promoted fields through the pointer
// without a nil check, so the engine keeps such a pointer set whenever the outer value exists
// (setCurrentUser); nil when the field is not a struct.
func embeddedStruct(t reflect.Type) reflect.Type {
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return nil
	}
	return t
}

// flatten adds the JSON keys of t to u, promoting the keys of embedded structs as encoding/json does.
func (s *Schema) flatten(u *Unit, t reflect.Type, prefix string, depth int, depths map[string]int, from string) error {
	for sf := range t.Fields() {
		if sf.Anonymous && embeddedStruct(sf.Type) != nil {
			if err := s.flatten(u, embeddedStruct(sf.Type), prefix+sf.Name+".", depth+1, depths, from); err != nil {
				return err
			}
			continue
		}
		if !sf.IsExported() {
			continue
		}
		key := jsonKey(sf)
		if key == "" {
			continue
		}
		// encoding/json keeps the shallowest field of a key; a deeper one is shadowed
		if depths[key] != depth {
			continue
		}
		if outputOnly(sf.Type) {
			continue
		}
		if u.Known[key] {
			continue
		}
		u.Known[key] = true
		f, err := s.field(sf.Type, key, prefix+sf.Name, from+"."+key)
		if err != nil {
			return fmt.Errorf("%s.%s: %w", u.Name, key, err)
		}
		f.JSON = key
		f.Name = sf.Name
		f.Access = prefix + sf.Name
		f.OmitEmpty = hasOmitEmpty(sf)
		bt := structtag.BundleTag(sf.Tag.Get("bundle"))
		f.Internal, f.ReadOnly = bt.Internal(), bt.ReadOnly()
		if declaresForceSend(t) {
			f.ForceSend = prefix + "ForceSendFields"
		}
		u.Fields = append(u.Fields, f)
	}
	return nil
}

// outputOnly is whether a field holds a section the CLI adds to its output (config.Root's
// __locations and __references), not configuration: its type is of the deprecated libs/dyn, which
// the engine does not import. No file writes such a section, so the engine has no code for it.
func outputOnly(t reflect.Type) bool {
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return strings.Contains(t.PkgPath()+"/", "/libs/dyn/")
}

// hasOmitEmpty is whether a field's JSON tag has omitempty (or omitzero, which drops the same zero values).
func hasOmitEmpty(sf reflect.StructField) bool {
	_, opts, _ := strings.Cut(sf.Tag.Get("json"), ",")
	return strings.Contains(","+opts+",", ",omitempty,") || strings.Contains(","+opts+",", ",omitzero,")
}

// declaresForceSend is whether struct t has its own ForceSendFields list (a promoted one is not used).
func declaresForceSend(t reflect.Type) bool {
	for sf := range t.Fields() {
		if sf.Name == "ForceSendFields" && !sf.Anonymous {
			return true
		}
	}
	return false
}

// jsonKey is the JSON key of a field, or "" when the field is not encoded.
func jsonKey(sf reflect.StructField) string {
	key := sf.Name
	if tag, ok := sf.Tag.Lookup("json"); ok {
		name, _, _ := strings.Cut(tag, ",")
		if name == "-" {
			return ""
		}
		if name != "" {
			key = name
		}
	}
	return key
}

// jsonDepths maps every JSON key of t, promoted from embedded structs, to the depth of the field
// that encoding/json uses for it: the shallowest one.
func jsonDepths(t reflect.Type, depth int, out map[string]int) map[string]int {
	for sf := range t.Fields() {
		if sf.Anonymous && embeddedStruct(sf.Type) != nil {
			jsonDepths(embeddedStruct(sf.Type), depth+1, out)
			continue
		}
		if !sf.IsExported() {
			continue
		}
		key := jsonKey(sf)
		if key == "" {
			continue
		}
		if d, ok := out[key]; !ok || depth < d {
			out[key] = depth
		}
	}
	return out
}

// field describes a decoded field of type t. Pointers and named types are unwrapped; the element
// of a list or map is described as a field too.
func (s *Schema) field(t reflect.Type, key, goName, from string) (*Field, error) {
	f := &Field{}
	ptr := t.Kind() == reflect.Pointer
	if ptr {
		t = t.Elem()
	}
	f.Ptr = ptr
	gt, err := s.goType(reflect.PointerTo(t))
	if err != nil {
		return nil, err
	}
	if !ptr {
		gt = gt[1:]
	}
	f.GoType = gt
	if t.Kind() == reflect.String {
		f.Enum = structinfo.For(t).Enum
	}
	switch t.Kind() {
	case reflect.String:
		f.Kind, f.Base = KString, "string"
	case reflect.Bool:
		f.Kind, f.Base = KBool, "bool"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		f.Kind, f.Base = KInt, "int64"
	case reflect.Float32, reflect.Float64:
		f.Kind, f.Base = KFloat, "float64"
	case reflect.Interface:
		f.Kind, f.Base = KAny, "any"
	case reflect.Struct:
		if slices.Contains(textTypes, t) {
			f.Kind, f.Base = KText, gt
			break
		}
		if _, err := s.qualName(t); err != nil {
			return nil, err
		}
		u, err := s.unit(t, from)
		if err != nil {
			return nil, err
		}
		f.Kind, f.Unit = KObj, u
	case reflect.Slice:
		e, err := s.field(t.Elem(), key, goName, from)
		if err != nil {
			return nil, err
		}
		if e.Kind != KObj && !e.plain() {
			return nil, fmt.Errorf("list of %v is not supported", e.Kind)
		}
		f.Kind, f.Elem = KList, e
		f.Base = "[]" + e.GoType
	case reflect.Map:
		if t.Key().Kind() != reflect.String {
			return nil, fmt.Errorf("map key %s is not a string", t.Key())
		}
		kt, err := s.goType(t.Key())
		if err != nil {
			return nil, err
		}
		e, err := s.field(t.Elem(), key, goName, from)
		if err != nil {
			return nil, err
		}
		if e.Kind != KObj && !e.plain() {
			return nil, fmt.Errorf("map of %v is not supported", e.Kind)
		}
		f.Kind, f.Elem, f.KeyType = KMap, e, kt
	default:
		return nil, fmt.Errorf("kind %s is not supported", t.Kind())
	}
	if f.Kind == KString || f.Kind == KBool || f.Kind == KInt || f.Kind == KFloat || f.Kind == KAny {
		// Named types keep their own name, so the decoder assigns a conversion.
		if t.Name() != "" && t.PkgPath() != "" {
			f.Base = t.Name()
		}
	}
	return f, nil
}

// Sorted returns the units in a stable order: by name.
func (s *Schema) Sorted() []*Unit {
	out := append([]*Unit(nil), s.Order...)
	slices.SortFunc(out, func(a, b *Unit) int { return strings.Compare(a.Name, b.Name) })
	return out
}
