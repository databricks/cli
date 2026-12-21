package merge

import (
	"strings"
	"testing"

	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestElementByKey(t *testing.T) {
	vin := dyn.V([]dyn.Value{
		dyn.V(map[string]dyn.Value{
			"key":   dyn.V("foo"),
			"value": dyn.V(42),
		}),
		dyn.V(map[string]dyn.Value{
			"key":   dyn.V("bar"),
			"value": dyn.V(43),
		}),
		dyn.V(map[string]dyn.Value{
			// Use upper case key to test that the resulting element has its
			// key field assigned to the output of the key function.
			// The key function in this test returns the lower case version of the key.
			"key":   dyn.V("FOO"),
			"value": dyn.V(44),
		}),
	})

	keyFunc := func(v dyn.Value) string {
		return strings.ToLower(v.MustString())
	}

	vout, err := dyn.MapByPath(vin, dyn.EmptyPath, ElementsByKey("key", keyFunc))
	require.NoError(t, err)
	assert.Len(t, vout.MustSequence(), 2)
	assert.Equal(t,
		map[string]any{
			"key":   "foo",
			"value": 44,
		}, vout.Index(0).AsAny(),
	)
	assert.Equal(t,
		map[string]any{
			"key":   "bar",
			"value": 43,
		}, vout.Index(1).AsAny(),
	)
}

func TestElementByKeyPreservesLocations(t *testing.T) {
	loc := diag.Location{File: "config.yml", Line: 10, Column: 5}
	vin := dyn.V([]dyn.Value{
		dyn.V(map[string]dyn.Value{
			"key":   dyn.NewValue("foo", []diag.Location{loc}),
			"value": dyn.V(42),
		}),
	})

	keyFunc := func(v dyn.Value) string {
		return v.MustString()
	}

	vout, err := dyn.MapByPath(vin, dyn.EmptyPath, ElementsByKey("key", keyFunc))
	require.NoError(t, err)

	// Verify the key field retains its original location.
	keyValue := vout.Index(0).Get("key")
	assert.Equal(t, loc, keyValue.Location())
}

func TestElementByKeyWithOverride(t *testing.T) {
	vin := dyn.V([]dyn.Value{
		dyn.V(map[string]dyn.Value{
			"key":   dyn.V("foo"),
			"value": dyn.V(42),
		}),
		dyn.V(map[string]dyn.Value{
			"key":   dyn.V("bar"),
			"value": dyn.V(43),
		}),
		dyn.V(map[string]dyn.Value{
			"key":        dyn.V("foo"),
			"othervalue": dyn.V(44),
		}),
	})

	keyFunc := func(v dyn.Value) string {
		return strings.ToLower(v.MustString())
	}

	vout, err := dyn.MapByPath(vin, dyn.EmptyPath, ElementsByKeyWithOverride("key", keyFunc))
	require.NoError(t, err)
	assert.Len(t, vout.MustSequence(), 2)
	assert.Equal(t,
		map[string]any{
			"key":        "foo",
			"othervalue": 44,
		}, vout.Index(0).AsAny(),
	)
	assert.Equal(t,
		map[string]any{
			"key":   "bar",
			"value": 43,
		}, vout.Index(1).AsAny(),
	)
}

func TestElementsByKeyKeepsElementsWithEmptyKey(t *testing.T) {
	vin := dyn.V([]dyn.Value{
		dyn.V(map[string]dyn.Value{"value": dyn.V(1)}),
		dyn.V(map[string]dyn.Value{"key": dyn.V("b"), "value": dyn.V(2)}),
		dyn.V(map[string]dyn.Value{"value": dyn.V(3)}),
		dyn.V(map[string]dyn.Value{"key": dyn.V("a"), "value": dyn.V(4)}),
	})

	keyFunc := func(v dyn.Value) string {
		s, _ := v.AsString()
		return s
	}

	vout, err := dyn.MapByPath(vin, dyn.EmptyPath, ElementsByKey("key", keyFunc))
	require.NoError(t, err)
	assert.Equal(t, []any{
		map[string]any{"value": 1},
		map[string]any{"key": "b", "value": 2},
		map[string]any{"value": 3},
		map[string]any{"key": "a", "value": 4},
	}, vout.AsAny())

	vout, err = dyn.MapByPath(vin, dyn.EmptyPath, ElementsBySortedKey("key", keyFunc))
	require.NoError(t, err)
	assert.Equal(t, []any{
		map[string]any{"key": "a", "value": 4},
		map[string]any{"key": "b", "value": 2},
		map[string]any{"value": 1},
		map[string]any{"value": 3},
	}, vout.AsAny())
}
