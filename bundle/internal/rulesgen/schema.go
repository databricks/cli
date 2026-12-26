package main

import (
	"reflect"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
)

// step is one step from config.Root to a field: a struct field, or the value of a map entry.
type step struct {
	// field is the Go field name, or "" for a map entry.
	field string
	// ptr is set when the field or the map value is a pointer.
	ptr bool
	// segs is the number of path segments up to and including this step; an embedded struct
	// adds none.
	segs int
}

// configField is a field of config.Root that a rule can read or write. Its path has "*" for a
// map key.
type configField struct {
	path  string
	segs  []string
	steps []step
	typ   reflect.Type
}

// schema holds the fields of config.Root by path and by the name their Go field names spell.
type schema struct {
	byPath map[string]*configField
	byName map[string][]string
}

func newSchema() *schema {
	s := &schema{byPath: map[string]*configField{}, byName: map[string][]string{}}
	s.walk(reflect.TypeFor[config.Root](), nil, nil, map[reflect.Type]bool{})
	for p := range s.byPath {
		name := goName(p)
		s.byName[name] = append(s.byName[name], p)
	}
	return s
}

// walk records the fields of struct t. Lists are not entered: rules on their elements are not
// supported yet.
func (s *schema) walk(t reflect.Type, segs []string, steps []step, onStack map[reflect.Type]bool) {
	onStack[t] = true
	defer delete(onStack, t)
	for f := range t.Fields() {
		if !f.IsExported() {
			continue
		}
		jsonName, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if jsonName == "-" {
			continue
		}
		embedded := f.Anonymous && jsonName == ""
		segCount := len(segs) + 1
		if embedded {
			segCount = len(segs)
		}
		fieldSteps := append(append([]step{}, steps...), step{field: f.Name, ptr: f.Type.Kind() == reflect.Pointer, segs: segCount})
		if embedded {
			if ft := deref(f.Type); ft.Kind() == reflect.Struct && !onStack[ft] {
				s.walk(ft, segs, fieldSteps, onStack)
			}
			continue
		}
		if jsonName == "" {
			continue
		}
		s.add(append(append([]string{}, segs...), jsonName), fieldSteps, f.Type, onStack)
	}
}

func (s *schema) add(segs []string, steps []step, t reflect.Type, onStack map[reflect.Type]bool) {
	p := strings.Join(segs, ".")
	s.byPath[p] = &configField{path: p, segs: segs, steps: steps, typ: t}
	ft := deref(t)
	switch {
	case ft.Kind() == reflect.Struct && !onStack[ft]:
		s.walk(ft, segs, steps, onStack)
	case ft.Kind() == reflect.Map && ft.Key().Kind() == reflect.String:
		elem := ft.Elem()
		elemSteps := append(append([]step{}, steps...), step{ptr: elem.Kind() == reflect.Pointer, segs: len(segs) + 1})
		s.add(append(append([]string{}, segs...), "*"), elemSteps, elem, onStack)
	}
}

func deref(t reflect.Type) reflect.Type {
	if t.Kind() == reflect.Pointer {
		return t.Elem()
	}
	return t
}

// goName spells a path with the Go names of its keys: workspace.root_path is WorkspaceRootPath.
func goName(p string) string {
	var sb strings.Builder
	for key := range strings.SplitSeq(p, ".") {
		for part := range strings.SplitSeq(key, "_") {
			if part != "" && part != "*" {
				sb.WriteString(strings.ToUpper(part[:1]) + part[1:])
			}
		}
	}
	return sb.String()
}

// hasBundleField reports whether bundle.Bundle has an exported field of that name.
func hasBundleField(name string) bool {
	f, ok := reflect.TypeFor[bundle.Bundle]().FieldByName(name)
	return ok && f.IsExported()
}
