package bundletest

import (
	"slices"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/convert"
)

// The helpers of this file serve the differential of bundle/spec/corpus, which compares the bundle
// loader with the spec engine and the spec interpreter. They hold what the comparison needs of the
// loader's dynamic values, so that the tool does not import libs/dyn, and go away with the loader.

// ValidateOutput is the configuration of b as "bundle validate -o json" prints it
// (cmd/bundle/validate.go renderJsonOutput): root, which is b's configuration or a redacted copy
// of it, converted with the dynamic value of the configuration as the reference.
func ValidateOutput(b *bundle.Bundle, root *config.Root) (any, error) {
	converted, err := convert.FromTyped(root, b.Config.Value())
	if err != nil {
		return nil, err
	}
	return converted.AsAny(), nil
}

// PlainTree is plain data (maps, lists, scalars, nil) read into the config types the way the
// loader reads the tree of a file: normalized against the types, then converted.
type PlainTree struct {
	Root            config.Root
	raw, normalized dyn.Value
}

// ReadPlainTree reads tree into the config types.
func ReadPlainTree(tree any) (*PlainTree, error) {
	t := &PlainTree{raw: plainValue(tree)}
	t.normalized, _ = convert.Normalize(&t.Root, t.raw)
	if err := convert.ToTyped(&t.Root, t.normalized); err != nil {
		return nil, err
	}
	return t, nil
}

// Output is root, which is t.Root or a redacted copy of it, as "bundle validate -o json" prints
// it, with the tree as the reference: a value of the tree that the types cannot hold is kept.
func (t *PlainTree) Output(root *config.Root) (any, error) {
	converted, err := convert.FromTyped(root, t.normalized)
	if err != nil {
		return nil, err
	}
	return converted.AsAny(), nil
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
	plainConversions(nil, t.raw, t.normalized, &out)
	return out
}

func plainConversions(path []any, a, b dyn.Value, out *[]PlainConversion) {
	switch a.Kind() {
	case dyn.KindMap:
		if b.Kind() != dyn.KindMap {
			break
		}
		bm := b.MustMap()
		for _, p := range a.MustMap().Pairs() {
			k := p.Key.MustString()
			at := append(slices.Clip(path), k)
			bv, ok := bm.GetByString(k)
			if !ok {
				if p.Value.Kind() != dyn.KindNil {
					*out = append(*out, PlainConversion{Path: at, From: p.Value.Kind().String()})
				}
				continue
			}
			plainConversions(at, p.Value, bv, out)
		}
		return
	case dyn.KindSequence:
		if b.Kind() != dyn.KindSequence {
			break
		}
		for i, e := range a.MustSequence() {
			if i < len(b.MustSequence()) {
				plainConversions(append(slices.Clip(path), i), e, b.MustSequence()[i], out)
			}
		}
		return
	default:
	}
	if a.Kind() != b.Kind() && a.Kind() != dyn.KindNil {
		*out = append(*out, PlainConversion{Path: path, From: a.Kind().String(), To: b.Kind().String(), Value: a.AsAny()})
	}
}

// plainValue is plain data as a dynamic value without locations.
func plainValue(x any) dyn.Value {
	switch x := x.(type) {
	case nil:
		return dyn.NilValue
	case map[string]any:
		m := make(map[string]dyn.Value, len(x))
		for k, v := range x {
			m[k] = plainValue(v)
		}
		return dyn.V(m)
	case []any:
		l := make([]dyn.Value, len(x))
		for i, v := range x {
			l[i] = plainValue(v)
		}
		return dyn.V(l)
	}
	return dyn.V(x)
}

// NormalizePlain is plain data read against the config types as the loader reads the tree of a
// file: wrong kinds and unknown keys dropped, scalars converted to the type of their field.
func NormalizePlain(tree any) any {
	n, _ := convert.Normalize(config.Root{}, plainValue(tree))
	return plainData(n)
}

func plainData(v dyn.Value) any {
	switch v.Kind() {
	case dyn.KindMap:
		out := map[string]any{}
		for _, p := range v.MustMap().Pairs() {
			out[p.Key.MustString()] = plainData(p.Value)
		}
		return out
	case dyn.KindSequence:
		var out []any
		for _, c := range v.MustSequence() {
			out = append(out, plainData(c))
		}
		return out
	case dyn.KindInt:
		return v.MustInt()
	case dyn.KindNil, dyn.KindInvalid:
		return nil
	default:
	}
	return v.AsAny()
}

// ConfigTree is the dynamic value of the configuration of b as plain data.
func ConfigTree(b *bundle.Bundle) any {
	return plainData(b.Config.Value())
}
