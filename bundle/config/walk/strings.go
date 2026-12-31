package walk

import (
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/databricks/cli/libs/structs/structinfo"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/structs/structpath"
)

// Mode selects the strings [Strings] visits.
type Mode int

const (
	// WithReferences visits the strings that contain a variable reference ("${").
	WithReferences Mode = iota
	// NonEmpty visits every non-empty string.
	NonEmpty
	// EmptyFields visits the struct fields with omitempty that hold an empty string
	// and are still present: forced, or a pointer or interface holding "".
	EmptyFields
)

// StringFunc is called for a visited string s at n. It returns a replacement and
// whether to store it.
type StringFunc func(n *Node, s string) (string, bool)

// Strings calls fn for the strings of the configuration selected by mode, by the cached
// struct information of libs/structs/structinfo (strings_engine.go). Pure references in
// fields that cannot hold a string are not strings: see [config.Root.References].
//
// Possible optimization: processors that run back to back (e.g. reference collection and the
// workspace-prefix rewrite) could share one walk: visit every string with its kind
// (empty, plain, containing "${", pure reference) and dispatch to each processor,
// paying for the traversal once. Phase ordering limits which ones can be combined.
func Strings(root *config.Root, mode Mode, fn StringFunc) {
	c := &stringsWalk{mode: mode, fn: fn}
	c.strct(rootInfo(), c.root(RootWithReferences(root)), reflect.ValueOf(root).Elem())
}

// StringsWithoutResources is [Strings] for the configuration outside "resources".
func StringsWithoutResources(root *config.Root, mode Mode, fn StringFunc) {
	c := &stringsWalk{mode: mode, fn: fn, skipResources: true}
	c.strct(rootInfo(), c.root(RootWithReferences(root)), reflect.ValueOf(root).Elem())
}

// ResourceStrings is [Strings] for "resources" only.
func ResourceStrings(root *config.Root, mode Mode, fn StringFunc) {
	c := &stringsWalk{mode: mode, fn: fn}
	n := rootWithReferencesUnder(root, structpath.NewStringKey(nil, "resources"))
	c.strct(resourcesInfo(), c.child(&n, "resources"), reflect.ValueOf(&root.Resources).Elem())
}

// ResourceStringsOf is [Strings] for the resource name of type typ.
func ResourceStringsOf(root *config.Root, typ, name string, mode Mode, fn StringFunc) {
	c := &stringsWalk{mode: mode, fn: fn}
	n := rootWithReferencesUnder(root, structpath.NewPath(nil, "resources", typ, name))
	rn := n.Child("resources")
	c.resource(&rn, &root.Resources, typ, name)
}

// VariableLookupStrings is [Strings] for the lookups of the variables
// ("variables.*.lookup"), in the order of the variable names.
func VariableLookupStrings(root *config.Root, mode Mode, fn StringFunc) {
	c := &stringsWalk{mode: mode, fn: fn}
	n := rootWithReferencesUnder(root, structpath.NewStringKey(nil, "variables"))
	vn := n.Child("variables")
	for _, k := range sortedKeys(root.Variables) {
		v := root.Variables[k]
		if v == nil || v.Lookup == nil {
			continue
		}
		ch := vn.Child(k)
		ln := ch.Child("lookup")
		c.strct(lookupInfo(), c.root(ln), reflect.ValueOf(v.Lookup).Elem())
		c.pop()
	}
}

type stringsWalk struct {
	arena
	mode          Mode
	fn            StringFunc
	skipResources bool
}

func (c *stringsWalk) match(s string) bool {
	switch c.mode {
	case WithReferences:
		return strings.Contains(s, "${")
	case NonEmpty:
		return s != ""
	default:
		return false
	}
}

// any visits the strings of a dynamic value (e.g. a variable value): the maps, slices
// and strings that decoding produces.
func (c *stringsWalk) any(n *Node, v *any) {
	switch x := (*v).(type) {
	case string:
		if c.match(x) {
			if r, ok := c.fn(n, x); ok {
				*v = r
			}
		}
	case map[string]any:
		for _, k := range sortedKeys(x) {
			e := x[k]
			ch := n.Child(k)
			c.any(&ch, &e)
			x[k] = e
		}
	case []any:
		for i := range x {
			ch := n.Elem(i)
			c.any(&ch, &x[i])
		}
	case nil, bool, int, int64, float64:
		// Scalars decoded into a dynamic value hold no strings.
	default:
		// Other values set from code (typed maps, slices, structs, named strings).
		rv := reflect.ValueOf(v).Elem()
		c.value(n, rv)
	}
}

// value visits the strings of the dynamic value v, which is settable.
func (c *stringsWalk) value(n *Node, v reflect.Value) {
	switch v.Kind() {
	case reflect.Interface, reflect.Pointer:
		if v.IsNil() {
			return
		}
		e := v.Elem()
		if v.Kind() == reflect.Interface {
			// Interface values are not settable: visit a copy and store it back.
			cp := reflect.New(e.Type()).Elem()
			cp.Set(e)
			c.value(n, cp)
			v.Set(cp)
			return
		}
		c.value(n, e)
	case reflect.String:
		if s := v.String(); c.match(s) {
			if r, ok := c.fn(n, s); ok {
				v.SetString(r)
			}
		}
	case reflect.Slice, reflect.Array:
		for i := range v.Len() {
			ch := n.Elem(i)
			c.value(&ch, v.Index(i))
		}
	case reflect.Map:
		if v.Type().Key().Kind() != reflect.String {
			return
		}
		keys := v.MapKeys()
		slices.SortFunc(keys, func(a, b reflect.Value) int { return strings.Compare(a.String(), b.String()) })
		for _, k := range keys {
			e := reflect.New(v.Type().Elem()).Elem()
			e.Set(v.MapIndex(k))
			ch := n.Child(k.String())
			c.value(&ch, e)
			v.SetMapIndex(k, e)
		}
	case reflect.Struct:
		info := structinfo.StructOf(v.Type())
		for _, f := range info.List {
			ch := n.Child(f.Key)
			c.value(&ch, structinfo.FieldByIndex(v, f.Index))
		}
	default:
	}
}

// sortedKeys returns the keys of m in the order maps are visited.
func sortedKeys[K ~string, V any](m map[K]V) []K {
	return slices.Sorted(maps.Keys(m))
}
