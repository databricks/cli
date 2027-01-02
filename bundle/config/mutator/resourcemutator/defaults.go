package resourcemutator

import (
	"fmt"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config/resourcedefaults"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structvar"
)

// applyResourceDefaults sets the default values of resource fields that are not set
// (resourcedefaults.Defaults), in order. A field is set when it is zero, not forced
// and holds no reference; a struct or pointer on the way to it must be present.
func applyResourceDefaults(b *bundle.Bundle) error {
	for _, d := range resourcedefaults.Defaults {
		pattern, err := structpath.ParsePattern(d.Pattern)
		if err != nil {
			return fmt.Errorf("default %s: %w", d.Pattern, err)
		}
		var unset []*structpath.PathNode
		findUnset(b.Config.View(), pattern.AsSlice(), nil, &unset)
		for _, p := range unset {
			if err := b.Config.Set(p, d.Value(&b.Config)); err != nil {
				return err
			}
		}
	}
	return nil
}

// findUnset appends to unset the paths below x, at path, that match the pattern
// components rest and have no value.
func findUnset(x structvar.View, rest []*structpath.PatternNode, path *structpath.PathNode, unset *[]*structpath.PathNode) {
	if len(rest) == 0 {
		return
	}
	c := rest[0]
	switch {
	case c.DotStar():
		for k, child := range x.MapItems() {
			findUnset(child, rest[1:], structpath.NewStringKey(path, k), unset)
		}
	case c.BracketStar():
		for i, child := range x.Sequence() {
			findUnset(child, rest[1:], structpath.NewIndex(path, i), unset)
		}
	default:
		k, ok := c.StringKey()
		if !ok {
			return
		}
		child := x.Get(k)
		p := structpath.NewStringKey(path, k)
		if len(rest) == 1 {
			if !child.IsValid() && x.Kind() == structvar.KindMap {
				*unset = append(*unset, p)
			}
			return
		}
		if child.IsValid() {
			findUnset(child, rest[1:], p, unset)
		}
	}
}
