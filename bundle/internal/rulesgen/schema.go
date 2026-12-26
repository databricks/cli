package main

import (
	"reflect"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
)

// configField is a field of config.Root that a rule can read or write.
type configField struct {
	path string
	// Go field names from config.Root; ptr[i] is set when field i is a pointer.
	names []string
	ptr   []bool
	typ   reflect.Type
}

// schema holds the fields of config.Root by path and by the name their Go field names spell.
type schema struct {
	byPath map[string]*configField
	byName map[string][]string
}

func newSchema() *schema {
	s := &schema{byPath: map[string]*configField{}, byName: map[string][]string{}}
	s.walk(reflect.TypeFor[config.Root](), "", nil, nil, map[reflect.Type]bool{})
	for p := range s.byPath {
		name := goName(p)
		s.byName[name] = append(s.byName[name], p)
	}
	return s
}

// walk records the fields of struct t. Maps and lists are not entered: rules on their elements
// are not supported yet.
func (s *schema) walk(t reflect.Type, prefix string, names []string, ptr []bool, onStack map[reflect.Type]bool) {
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
		fieldNames := append(append([]string{}, names...), f.Name)
		fieldPtr := append(append([]bool{}, ptr...), f.Type.Kind() == reflect.Pointer)
		ft := f.Type
		if ft.Kind() == reflect.Pointer {
			ft = ft.Elem()
		}
		if f.Anonymous && jsonName == "" {
			if ft.Kind() == reflect.Struct && !onStack[ft] {
				s.walk(ft, prefix, fieldNames, fieldPtr, onStack)
			}
			continue
		}
		if jsonName == "" {
			continue
		}
		p := jsonName
		if prefix != "" {
			p = prefix + "." + jsonName
		}
		s.byPath[p] = &configField{path: p, names: fieldNames, ptr: fieldPtr, typ: f.Type}
		if ft.Kind() == reflect.Struct && !onStack[ft] {
			s.walk(ft, p, fieldNames, fieldPtr, onStack)
		}
	}
}

// goName spells a path with the Go names of its keys: workspace.root_path is WorkspaceRootPath.
func goName(p string) string {
	var sb strings.Builder
	for key := range strings.SplitSeq(p, ".") {
		for part := range strings.SplitSeq(key, "_") {
			if part != "" {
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
