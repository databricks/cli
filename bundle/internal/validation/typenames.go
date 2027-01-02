package main

import (
	"path"
	"reflect"
	"strconv"
)

// typeNames spells Go types in generated code and collects the imports they need.
type typeNames struct {
	imports map[string]string // package path -> alias
	aliases map[string]bool
}

func newTypeNames() *typeNames {
	return &typeNames{imports: map[string]string{}, aliases: map[string]bool{"slices": true, "structvar": true}}
}

// typeName returns the Go name of t, importing its package.
func (g *typeNames) typeName(t reflect.Type) string {
	switch t.Kind() {
	case reflect.Pointer:
		return "*" + g.typeName(t.Elem())
	case reflect.Slice:
		return "[]" + g.typeName(t.Elem())
	case reflect.Map:
		return "map[" + g.typeName(t.Key()) + "]" + g.typeName(t.Elem())
	default:
	}
	if t.PkgPath() == "" {
		return t.String()
	}
	alias, ok := g.imports[t.PkgPath()]
	if !ok {
		alias = path.Base(t.PkgPath())
		for i := 2; g.aliases[alias]; i++ {
			alias = path.Base(t.PkgPath()) + strconv.Itoa(i)
		}
		g.aliases[alias] = true
		g.imports[t.PkgPath()] = alias
	}
	return alias + "." + t.Name()
}
