package main

import (
	"fmt"
	"path"
	"reflect"
	"slices"
	"strings"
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
)

// Field is one decoded field of a unit: a JSON key that is in the slice.
type Field struct {
	JSON   string
	Name   string // Go name of the field, promoted from an embedded struct when Access has a dot
	Access string // selector from the unit value, e.g. "JobSettings.Name"
	Kind   Kind
	Ptr    bool   // pointer to a scalar or a struct
	GoType string // the Go type of the field, e.g. "*jobs.QueueSettings"
	Elem   *Field // for KList and KMap: the element
	Unit   *Unit  // for KObj, and for an element of KList or KMap that is an object
	Class  string // merge class of a KList: "", "set" or "keyed(k)" (k is a Go field name in Key)
	Key    string // for keyed(k): the Go field name of the key
	Num    int    // index in the unit's F array
	Base   string // Go type of the scalar before any named type, e.g. "string" for Mode
}

// Unit is a struct type the generator emits a decoder, merge and meta for.
type Unit struct {
	Name    string // qualified, e.g. "resources.Job"
	Ident   string // identifier base, e.g. "Job"
	GoType  string // the type expression, e.g. "resources.Job"
	Fields  []*Field
	Known   map[string]bool // every JSON key of the struct, flattened, decoded or not
	Ignored []string        // known keys outside the slice: accepted without a warning
	typ     reflect.Type
	path    string
}

// Schema is the typed model of the config types, built at generate time from reflection.
type Schema struct {
	Units   map[string]*Unit
	Order   []*Unit
	Aliases map[string]string // package path -> import alias
	used    map[string]string // alias -> package path
	auto    []string          // units added by the "*" default, for the log
}

// sliceAllow lists, per struct, the JSON keys in the slice. "*" is every key, "-k" removes one.
// A struct reached through a decoded field without an entry gets "*" and is logged.
var sliceAllow = map[string][]string{
	"config.Root":         {"bundle", "workspace", "variables", "presets", "sync", "permissions", "run_as", "targets", "resources", "include", "experimental"},
	"config.Bundle":       {"*"},
	"config.Workspace":    {"*", "-current_user"},
	"config.Experimental": {"immutable_folder", "python_wheel_wrapper", "skip_name_prefix_for_schema", "use_legacy_run_as"},
	"config.Target":       {"bundle", "workspace", "variables", "presets", "sync", "permissions", "run_as", "mode", "compute_id", "cluster_id", "default", "resources", "git"},
	"config.Resources":    {"jobs"},
	"config.Deployment":   {"deployment_id", "fail_on_active_runs"},
	"resources.Job": {
		"name", "max_concurrent_runs", "queue", "tags", "schedule", "continuous", "trigger",
		"permissions", "run_as", "job_clusters", "tasks", "format", "edit_mode",
	},
	"jobs.Task":       {"task_key", "existing_cluster_id", "job_cluster_key", "environment_key", "new_cluster"},
	"jobs.JobCluster": {"job_cluster_key", "new_cluster"},
}

// SDK and config types that are not generated: a decoded field of one of them is a generate-time error.
var sdkNative = map[string]bool{"duration.Duration": true, "time.Time": true, "fieldmask.FieldMask": true}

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
		e, err := s.goType(t.Elem())
		return "map[string]" + e, err
	case reflect.Interface:
		return "any", nil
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
	allow, explicit := sliceAllow[name]
	if !explicit {
		allow = []string{"*"}
		s.auto = append(s.auto, name+" (from "+from+")")
	}
	u := &Unit{Name: name, Ident: t.Name(), GoType: name, Known: map[string]bool{}, typ: t, path: from}
	if strings.Contains(name, ".") {
		u.Ident = name[strings.Index(name, ".")+1:]
	}
	s.Units[name] = u
	if err := s.flatten(u, t, "", allow, from); err != nil {
		return nil, err
	}
	if err := u.checkAllow(allow); err != nil {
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

// flatten adds the JSON keys of t to u, promoting the keys of embedded structs as encoding/json does.
func (s *Schema) flatten(u *Unit, t reflect.Type, prefix string, allow []string, from string) error {
	for sf := range t.Fields() {
		sf := sf
		if sf.Anonymous && sf.Type.Kind() == reflect.Struct {
			if err := s.flatten(u, sf.Type, prefix+sf.Name+".", allow, from); err != nil {
				return err
			}
			continue
		}
		if !sf.IsExported() {
			continue
		}
		key := sf.Name
		if tag, ok := sf.Tag.Lookup("json"); ok {
			name, _, _ := strings.Cut(tag, ",")
			if name == "-" {
				continue
			}
			if name != "" {
				key = name
			}
		}
		u.Known[key] = true
		if !inSlice(allow, key) {
			u.Ignored = append(u.Ignored, key)
			continue
		}
		f, err := s.field(sf.Type, key, prefix+sf.Name, from+"."+key)
		if err != nil {
			return fmt.Errorf("%s.%s: %w", u.Name, key, err)
		}
		f.JSON = key
		f.Name = sf.Name
		f.Access = prefix + sf.Name
		u.Fields = append(u.Fields, f)
	}
	return nil
}

// checkAllow fails on an allowlist entry that names no key of the struct, so a typo is an error.
func (u *Unit) checkAllow(allow []string) error {
	keys := u.allKeys(u.typ)
	for _, a := range allow {
		if a == "*" || strings.HasPrefix(a, "-") {
			continue
		}
		if !slices.Contains(keys, a) {
			return fmt.Errorf("%s: allowed key %q does not exist", u.Name, a)
		}
	}
	return nil
}

// allKeys lists the JSON keys of t including promoted keys (used to check allowlists).
func (u *Unit) allKeys(t reflect.Type) []string {
	var out []string
	for sf := range t.Fields() {
		sf := sf
		if sf.Anonymous && sf.Type.Kind() == reflect.Struct {
			out = append(out, u.allKeys(sf.Type)...)
			continue
		}
		key := sf.Name
		if tag, ok := sf.Tag.Lookup("json"); ok {
			if name, _, _ := strings.Cut(tag, ","); name != "" {
				key = name
			}
		}
		out = append(out, key)
	}
	return out
}

func inSlice(allow []string, key string) bool {
	in := false
	for _, a := range allow {
		switch a {
		case "*":
			in = true
		case "-" + key:
			return false
		case key:
			in = true
		}
	}
	return in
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
		name, err := s.qualName(t)
		if err != nil {
			return nil, err
		}
		if sdkNative[name] {
			return nil, fmt.Errorf("SDK native type %s is not generated", name)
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
		if e.Kind != KString && e.Kind != KObj {
			return nil, fmt.Errorf("list of %v is not supported", e.Kind)
		}
		f.Kind, f.Elem = KList, e
		f.Base = "[]" + e.GoType
	case reflect.Map:
		if t.Key().Kind() != reflect.String {
			return nil, fmt.Errorf("map key %s is not a string", t.Key())
		}
		e, err := s.field(t.Elem(), key, goName, from)
		if err != nil {
			return nil, err
		}
		if e.Kind != KString && e.Kind != KObj {
			return nil, fmt.Errorf("map of %v is not supported", e.Kind)
		}
		f.Kind, f.Elem = KMap, e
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
