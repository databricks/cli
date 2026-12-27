package main

import (
	"reflect"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
)

// step is one step from config.Root to a field: a struct field, or an entry of a map or a list.
type step struct {
	// field is the Go field name, or "" for an entry.
	field string
	// list is set for a list element.
	list bool
	// ptr is set when the field or the map value is a pointer.
	ptr bool
	// segs is the number of path segments up to and including this step; an embedded struct
	// adds none.
	segs int
}

// configField is a field of config.Root that a rule can read or write. Its path has "*" for a
// map key and "[*]" for a list index.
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
	s.walk(reflect.TypeFor[config.Root](), nil, nil, map[reflect.Type]int{})
	for p := range s.byPath {
		name := goName(p)
		s.byName[name] = append(s.byName[name], p)
	}
	return s
}

// walk records the fields of struct t.
func (s *schema) walk(t reflect.Type, segs []string, steps []step, onStack map[reflect.Type]int) {
	// A type that holds itself (a for_each_task holds a task) is walked twice on the way down: its
	// nested level has paths, the one below that does not.
	onStack[t]++
	defer func() { onStack[t]-- }()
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
			if ft := deref(f.Type); ft.Kind() == reflect.Struct && onStack[ft] < 2 {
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

func (s *schema) add(segs []string, steps []step, t reflect.Type, onStack map[reflect.Type]int) {
	p := pathString(segs)
	s.byPath[p] = &configField{path: p, segs: segs, steps: steps, typ: t}
	ft := deref(t)
	switch {
	case ft.Kind() == reflect.Struct && onStack[ft] < 2:
		s.walk(ft, segs, steps, onStack)
	case ft.Kind() == reflect.Map && ft.Key().Kind() == reflect.String:
		elem := ft.Elem()
		elemSteps := append(append([]step{}, steps...), step{ptr: elem.Kind() == reflect.Pointer, segs: len(segs) + 1})
		s.add(append(append([]string{}, segs...), "*"), elemSteps, elem, onStack)
	case ft.Kind() == reflect.Slice && ft.Elem().Kind() != reflect.Uint8:
		elem := ft.Elem()
		elemSteps := append(append([]step{}, steps...), step{list: true, ptr: elem.Kind() == reflect.Pointer, segs: len(segs) + 1})
		s.add(append(append([]string{}, segs...), "[*]"), elemSteps, elem, onStack)
	}
}

// pathString joins segments as a path is written: a list index follows its list without a dot.
func pathString(segs []string) string {
	return strings.ReplaceAll(strings.Join(segs, "."), ".[*]", "[*]")
}

func isWildcard(seg string) bool {
	return seg == "*" || seg == "[*]"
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
	for key := range strings.SplitSeq(strings.ReplaceAll(p, "[*]", ""), ".") {
		for part := range strings.SplitSeq(key, "_") {
			if part != "" && part != "*" {
				sb.WriteString(strings.ToUpper(part[:1]) + part[1:])
			}
		}
	}
	return sb.String()
}

// hasBundleField reports whether bundle.Bundle has the exported field: a name, or names joined
// by dots for a field of a struct field (Telemetry.PresetsNamePrefixIsSet).
func hasBundleField(name string) bool {
	t := reflect.TypeFor[bundle.Bundle]()
	for part := range strings.SplitSeq(name, ".") {
		f, ok := deref(t).FieldByName(part)
		if !ok || !f.IsExported() {
			return false
		}
		t = f.Type
	}
	return true
}
