// Package dynref reports which paths of a [dyn.Value] were written with a
// ${...} reference, after the references have been resolved.
//
// Deprecated: do not import libs/dyn or its subpackages in new code. Keep data in
// typed Go structs and use libs/structs (structpath, structaccess, structwalk,
// structdiff) for paths and generic access. See .agents/rules/libs-dyn.md.
package dynref

import (
	"slices"

	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/dynvar"
)

const (
	// Version is the version of the reference information structure.
	// Increment if the structure changes.
	Version = 1
)

// References is a structure that holds reference information for a [dyn.Value].
// Paths are the string representation of a [dyn.Path], as in [dynloc.Locations].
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

// Snapshot holds the strings of a [dyn.Value] that contain ${...}
// references, keyed by their location.
//
// A resolved value keeps the location of the string it replaced, and carries it
// through later merging and reordering. A path noted at this point would not
// survive that.
//
// The location is all that ties a value to its expression. A value rebuilt
// without its location is not reported, and entries of a list that changes
// length through the typed configuration take each other's locations.
type Snapshot map[diag.Location]string

// NewSnapshot returns the strings in v that contain ${...} references.
// Call it before the references are resolved.
func NewSnapshot(v dyn.Value) Snapshot {
	s := Snapshot{}
	_ = dyn.WalkReadOnly(v, func(_ dyn.Path, v dyn.Value) error {
		ref, ok := dynvar.NewRef(v)
		// A value without a location cannot be found again.
		if ok && v.Location().File != "" {
			s[v.Location()] = ref.Str
		}
		return nil
	})
	return s
}

// Build constructs a [References] object for v, the value s was taken from
// after its references were resolved. Expressions at a path for which
// sensitive returns true are left out, because they may hold literal text.
func Build(v dyn.Value, s Snapshot, sensitive func(dyn.Path) bool) References {
	r := References{
		Version:     Version,
		Expressions: map[string]string{},
		Variables:   map[string][]string{},
		Resources:   map[string][]string{},
		Other:       map[string][]string{},
	}

	_ = dyn.WalkReadOnly(v, func(p dyn.Path, v dyn.Value) error {
		expr, ok := s[v.Location()]
		if !ok {
			return nil
		}

		path := p.String()
		if !sensitive(p) {
			r.Expressions[path] = expr
		}

		// A snapshot only holds strings with at least one reference.
		ref, _ := dynvar.NewRef(dyn.V(expr))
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
	if name, ok := dynvar.VariableName(key); ok {
		r.Variables[name] = append(r.Variables[name], path)
		return
	}

	// Only an invalid path fails to parse, and it has no components.
	p, _ := dyn.NewPathFromString(key)
	if len(p) >= 3 && p[0].Key() == "resources" {
		resource := p[:3].String()
		r.Resources[resource] = append(r.Resources[resource], path)
		return
	}

	r.Other[key] = append(r.Other[key], path)
}

// sortPaths sorts the paths of every entry and drops the duplicates that an
// expression with several references to the same entry leaves behind.
func sortPaths(m map[string][]string) {
	for key, paths := range m {
		slices.Sort(paths)
		m[key] = slices.Compact(paths)
	}
}
