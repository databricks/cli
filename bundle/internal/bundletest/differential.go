package bundletest

import (
	"encoding/json"
	"maps"
	"slices"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/structs/structvar"
)

// The helpers of this file serve the differential of bundle/spec/corpus, which compares the bundle
// loader with the spec engine and the spec interpreter.

// PlainTree is plain data (maps, lists, scalars, nil) read into the config types the way the
// loader reads the tree of a file.
type PlainTree struct {
	Root config.Root
	raw  any
	sv   *structvar.StructVar
}

// ReadPlainTree reads tree into the config types.
func ReadPlainTree(tree any) (*PlainTree, error) {
	text, err := json.Marshal(tree)
	if err != nil {
		return nil, err
	}
	node, err := structvar.ParseJSON("", text)
	if err != nil {
		return nil, err
	}
	t := &PlainTree{raw: tree}
	// What the types cannot hold is dropped with a warning, as for a file.
	t.sv, _, err = structvar.DecodeYAMLNode("", node, &t.Root, nil)
	if err != nil {
		return nil, err
	}
	return t, nil
}

// Output is root, which is t.Root or a redacted copy of it, as "bundle validate -o json" prints
// it: a reference the types cannot hold is kept as the tree has it.
func (t *PlainTree) Output(root *config.Root) (any, error) {
	return structvar.NewView(root, t.sv.Refs, t.sv.Locations).Written().AsAny(), nil
}

// PlainConversion is a value of a plain tree that the config types read as another kind (To), or
// drop (To is empty). Path holds the keys (string) and the list indices (int) of the value.
type PlainConversion struct {
	Path     []any
	From, To string
	Value    any
}

// Conversions are the values of the tree that reading it into the config types changed.
func (t *PlainTree) Conversions() []PlainConversion {
	var out []PlainConversion
	plainConversions(nil, t.raw, t.sv.View().WrittenAll(), &out)
	return out
}

func plainConversions(path []any, a any, b structvar.View, out *[]PlainConversion) {
	switch a := a.(type) {
	case map[string]any:
		if b.Kind() != structvar.KindMap {
			break
		}
		for _, k := range slices.Sorted(maps.Keys(a)) {
			at := append(slices.Clip(path), k)
			bv := b.Get(k)
			if !bv.IsValid() {
				if a[k] != nil {
					*out = append(*out, PlainConversion{Path: at, From: plainKind(a[k]).String()})
				}
				continue
			}
			plainConversions(at, a[k], bv, out)
		}
		return
	case []any:
		if b.Kind() != structvar.KindSequence {
			break
		}
		for i, e := range a {
			if bv := b.Index(i); bv.IsValid() {
				plainConversions(append(slices.Clip(path), i), e, bv, out)
			}
		}
		return
	}
	if k := plainKind(a); k != b.Kind() && k != structvar.KindNil {
		*out = append(*out, PlainConversion{Path: path, From: k.String(), To: b.Kind().String(), Value: a})
	}
}

// plainKind is the kind of a value of plain data.
func plainKind(x any) structvar.Kind {
	switch x.(type) {
	case nil:
		return structvar.KindNil
	case map[string]any:
		return structvar.KindMap
	case []any:
		return structvar.KindSequence
	case string:
		return structvar.KindString
	case bool:
		return structvar.KindBool
	case int, int32, int64:
		return structvar.KindInt
	case float32, float64:
		return structvar.KindFloat
	default:
		return structvar.KindInvalid
	}
}
