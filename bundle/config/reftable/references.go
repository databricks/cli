// Package reftable reports which paths of the configuration were written with a
// ${...} reference, after the references have been resolved.
package reftable

import (
	"slices"

	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structvar"
)

const (
	// Version is the version of the reference information structure.
	// Increment if the structure changes.
	Version = 1
)

// References is a structure that holds reference information for the configuration.
// Paths are written as in [loctable.Locations]: keys joined by dots, without quoting.
type References struct {
	// Version is the version of the reference information.
	Version int `json:"version"`

	// Expressions maps a path to the string it held before the references in
	// it were resolved, for example "${var.catalog}.sales".
	Expressions map[string]string `json:"expressions"`

	// Variables maps a variable name to the paths whose expression holds any
	// reference under var.<name> or variables.<name>.
	Variables map[string][]string `json:"variables"`

	// Resources maps a resource, as "resources.<type>.<key>", to the paths
	// whose expression references one of its fields.
	Resources map[string][]string `json:"resources"`

	// Other maps every other reference, without the "${" and "}", to the
	// paths whose expression contains it. For example "bundle.target".
	Other map[string][]string `json:"other"`
}

// Snapshot holds the strings of the configuration that contain ${...}
// references, keyed by their location.
//
// A resolved value keeps the location of the string it replaced, and carries it
// through later merging and reordering. A path noted at this point would not
// survive that.
//
// The location is all that ties a value to its expression. A value rebuilt
// without its location is not reported, and entries of a list that changes
// length take each other's locations.
type Snapshot map[diag.Location]string

// NewSnapshot returns the strings in v that contain ${...} references.
// Call it before the references are resolved.
func NewSnapshot(v structvar.View) Snapshot {
	s := Snapshot{}
	_ = structvar.Walk(v, func(_ *structpath.PathNode, v structvar.View) error {
		str, ok := v.AsString()
		if !ok {
			return nil
		}
		ref, ok := structvar.NewRef(str)
		// A value without a location cannot be found again.
		if ok && v.Location().File != "" {
			s[v.Location()] = ref.Str
		}
		return nil
	})
	return s
}

// Build constructs a [References] object for v, the configuration s was taken
// from, after its references were resolved. Expressions at a path for which
// sensitive returns true are left out, because they may hold literal text.
func Build(v structvar.View, s Snapshot, sensitive func(*structpath.PathNode) bool) References {
	r := References{
		Version:     Version,
		Expressions: map[string]string{},
		Variables:   map[string][]string{},
		Resources:   map[string][]string{},
		Other:       map[string][]string{},
	}

	_ = structvar.Walk(v, func(p *structpath.PathNode, v structvar.View) error {
		if p == nil {
			return nil
		}
		expr, ok := s[v.Location()]
		if !ok {
			return nil
		}

		path := p.KeyString()
		if !sensitive(p) {
			r.Expressions[path] = expr
		}

		// A snapshot only holds strings with at least one reference.
		ref, _ := structvar.NewRef(expr)
		for _, key := range ref.References() {
			r.add(key, path)
		}
		return nil
	})

	sortPaths(r.Variables)
	sortPaths(r.Resources)
	sortPaths(r.Other)
	return r
}

// add files path under what the reference key, such as "var.foo", points to.
func (r *References) add(key, path string) {
	if name, ok := VariableName(key); ok {
		r.Variables[name] = append(r.Variables[name], path)
		return
	}

	p, err := structpath.ParsePath(key)
	if err == nil && p.Len() >= 3 && p.KeyAt(0) == "resources" {
		resource := p.Prefix(3).KeyString()
		r.Resources[resource] = append(r.Resources[resource], path)
		return
	}

	r.Other[key] = append(r.Other[key], path)
}

// VariableName returns the bundle variable that a reference like "var.foo" or
// "variables.foo.value" points to.
func VariableName(ref string) (string, bool) {
	p, err := structpath.ParsePath(ref)
	if err != nil || p.Len() < 2 {
		return "", false
	}
	switch p.KeyAt(0) {
	case "var", "variables":
		return p.KeyAt(1), p.KeyAt(1) != ""
	default:
		return "", false
	}
}

// sortPaths sorts the paths of every entry and drops the duplicates that an
// expression with several references to the same entry leaves behind.
func sortPaths(m map[string][]string) {
	for key, paths := range m {
		slices.Sort(paths)
		m[key] = slices.Compact(paths)
	}
}
