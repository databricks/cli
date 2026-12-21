package merge

import (
	"slices"
	"strings"

	"github.com/databricks/cli/libs/dyn"
)

type elementsByKey struct {
	key      string
	keyFunc  func(dyn.Value) string
	sortKeys bool
}

func (e elementsByKey) doMap(_ dyn.Path, v dyn.Value, mergeFunc func(a, b dyn.Value) (dyn.Value, error)) (dyn.Value, error) {
	// We know the type of this value is a sequence.
	// For additional defense, return self if it is not.
	elements, ok := v.AsSequence()
	if !ok {
		return v, nil
	}

	type entry struct {
		value  dyn.Value
		key    string
		hasKey bool
	}

	seen := make(map[string]int, len(elements))
	entries := make([]entry, 0, len(elements))

	// Iterate in natural order. For a given key, we first see the
	// base definition and merge instances that come after it.
	for i := range elements {
		kv := elements[i].Get(e.key)
		key := e.keyFunc(kv)

		// An element with an empty key (e.g. a null item or a map without the key
		// field) has nothing to merge on. Keep it as is, so validation reports the
		// missing key instead of it being merged with other such elements.
		if key == "" {
			entries = append(entries, entry{value: elements[i]})
			continue
		}

		// Register element with key if not yet seen before.
		idx, ok := seen[key]
		if !ok {
			seen[key] = len(entries)
			entries = append(entries, entry{value: elements[i], key: key, hasKey: true})
			continue
		}

		// Merge this instance into the reference.
		nv, err := mergeFunc(entries[idx].value, elements[i])
		if err != nil {
			return v, err
		}

		// Overwrite reference.
		entries[idx].value = nv
	}

	if e.sortKeys {
		// Elements without a key go last, in natural order.
		slices.SortStableFunc(entries, func(a, b entry) int {
			if a.hasKey != b.hasKey {
				if a.hasKey {
					return -1
				}
				return 1
			}
			return strings.Compare(a.key, b.key)
		})
	}

	// Gather resulting elements in natural order.
	out := make([]dyn.Value, 0, len(entries))
	for _, en := range entries {
		if !en.hasKey {
			out = append(out, en.value)
			continue
		}

		// Preserve the location from the original key value so that
		// downstream code can tell this field was defined in the YAML.
		keyLoc := en.value.Get(e.key).Locations()
		nv, err := dyn.Set(en.value, e.key, dyn.NewValue(en.key, keyLoc))
		if err != nil {
			return dyn.InvalidValue, err
		}
		out = append(out, nv)
	}

	return dyn.NewValue(out, v.Locations()), nil
}

func (e elementsByKey) Map(_ dyn.Path, v dyn.Value) (dyn.Value, error) {
	return e.doMap(nil, v, Merge)
}

func (e elementsByKey) MapWithOverride(p dyn.Path, v dyn.Value) (dyn.Value, error) {
	return e.doMap(nil, v, func(a, b dyn.Value) (dyn.Value, error) {
		return Override(a, b, OverrideVisitor{
			VisitInsert: func(_ dyn.Path, v dyn.Value) (dyn.Value, error) {
				return v, nil
			},
			VisitDelete: func(valuePath dyn.Path, left dyn.Value) error {
				return nil
			},
			VisitUpdate: func(_ dyn.Path, a, b dyn.Value) (dyn.Value, error) {
				return b, nil
			},
		})
	})
}

// ElementsByKey returns a [dyn.MapFunc] that operates on a sequence
// where each element is a map. It groups elements by a key and merges
// elements with the same key.
//
// The function that extracts the key from an element is provided as
// a parameter. The resulting elements get their key field overwritten
// with the value as returned by the key function. Elements for which it
// returns an empty string are kept unchanged and are not merged.
func ElementsByKey(key string, keyFunc func(dyn.Value) string) dyn.MapFunc {
	return elementsByKey{key, keyFunc, false}.Map
}

func ElementsBySortedKey(key string, keyFunc func(dyn.Value) string) dyn.MapFunc {
	return elementsByKey{key, keyFunc, true}.Map
}

func ElementsByKeyWithOverride(key string, keyFunc func(dyn.Value) string) dyn.MapFunc {
	return elementsByKey{key, keyFunc, false}.MapWithOverride
}
