package dynvar_test

import (
	"testing"

	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/dynvar"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func getByPath(t *testing.T, v dyn.Value, path string) dyn.Value {
	v, err := dyn.Get(v, path)
	require.NoError(t, err)
	return v
}

func TestResolve(t *testing.T) {
	in := dyn.V(map[string]dyn.Value{
		"a": dyn.V("a"),
		"b": dyn.V("${a}"),
		"c": dyn.V("${a}"),
	})

	out, err := dynvar.Resolve(in, dynvar.DefaultLookup(in))
	require.NoError(t, err)

	assert.Equal(t, "a", getByPath(t, out, "a").MustString())
	assert.Equal(t, "a", getByPath(t, out, "b").MustString())
	assert.Equal(t, "a", getByPath(t, out, "c").MustString())
}

func TestResolveKeepsSourceText(t *testing.T) {
	in := dyn.V(map[string]dyn.Value{
		"a": dyn.V(12345678901234.0).WithSourceText("0012345678901234"),
		"b": dyn.V("${a}"),
		"c": dyn.V("id-${a}"),
	})

	out, err := dynvar.Resolve(in, dynvar.DefaultLookup(in))
	require.NoError(t, err)

	text, ok := getByPath(t, out, "b").SourceText()
	assert.True(t, ok)
	assert.Equal(t, "0012345678901234", text)
	assert.Equal(t, "id-0012345678901234", getByPath(t, out, "c").MustString())

	// Earlier CLI versions interpolated the number with fmt.Sprint.
	legacy, ok := getByPath(t, out, "c").LegacyText()
	assert.True(t, ok)
	assert.Equal(t, "id-1.2345678901234e+13", legacy)
}

func TestResolveKeepsLegacyText(t *testing.T) {
	in := dyn.V(map[string]dyn.Value{
		"name":  dyn.V("2024.10").WithLegacyText("2024.1"),
		"plain": dyn.V("x"),
		"root":  dyn.V("~/.bundle/${name}/${plain}"),
		"pure":  dyn.V("${name}"),
		"same":  dyn.V("v-${plain}"),
	})

	out, err := dynvar.Resolve(in, dynvar.DefaultLookup(in))
	require.NoError(t, err)

	assert.Equal(t, "~/.bundle/2024.10/x", getByPath(t, out, "root").MustString())
	legacy, ok := getByPath(t, out, "root").LegacyText()
	assert.True(t, ok)
	assert.Equal(t, "~/.bundle/2024.1/x", legacy)

	legacy, ok = getByPath(t, out, "pure").LegacyText()
	assert.True(t, ok)
	assert.Equal(t, "2024.1", legacy)

	_, ok = getByPath(t, out, "same").LegacyText()
	assert.False(t, ok)
}

func TestResolveNotFound(t *testing.T) {
	in := dyn.V(map[string]dyn.Value{
		"b": dyn.V("${a}"),
	})

	_, err := dynvar.Resolve(in, dynvar.DefaultLookup(in))
	require.ErrorContains(t, err, `reference does not exist: ${a}`)
}

func TestResolveNotFoundSuggestsCloseKey(t *testing.T) {
	in := dyn.V(map[string]dyn.Value{
		"host": dyn.V("example.com"),
		"b":    dyn.V("${hst}"),
	})

	_, err := dynvar.Resolve(in, dynvar.DefaultLookup(in))
	require.ErrorContains(t, err, "reference does not exist: ${hst}")

	var refErr *dynvar.ReferenceError
	require.ErrorAs(t, err, &refErr)
	assert.Equal(t, []string{"host"}, refErr.Suggestions)
}

func TestResolveWithNesting(t *testing.T) {
	in := dyn.V(map[string]dyn.Value{
		"a": dyn.V("${f.a}"),
		"f": dyn.V(map[string]dyn.Value{
			"a": dyn.V("a"),
			"b": dyn.V("${f.a}"),
		}),
	})

	out, err := dynvar.Resolve(in, dynvar.DefaultLookup(in))
	require.NoError(t, err)

	assert.Equal(t, "a", getByPath(t, out, "a").MustString())
	assert.Equal(t, "a", getByPath(t, out, "f.a").MustString())
	assert.Equal(t, "a", getByPath(t, out, "f.b").MustString())
}

func TestResolveWithRecursion(t *testing.T) {
	in := dyn.V(map[string]dyn.Value{
		"a": dyn.V("a"),
		"b": dyn.V("${a}"),
		"c": dyn.V("${b}"),
	})

	out, err := dynvar.Resolve(in, dynvar.DefaultLookup(in))
	require.NoError(t, err)

	assert.Equal(t, "a", getByPath(t, out, "a").MustString())
	assert.Equal(t, "a", getByPath(t, out, "b").MustString())
	assert.Equal(t, "a", getByPath(t, out, "c").MustString())
}

func TestResolveWithRecursionLoop(t *testing.T) {
	in := dyn.V(map[string]dyn.Value{
		"a": dyn.V("a"),
		"b": dyn.V("${c}"),
		"c": dyn.V("${d}"),
		"d": dyn.V("${b}"),
	})

	_, err := dynvar.Resolve(in, dynvar.DefaultLookup(in))
	assert.ErrorContains(t, err, "cycle detected in field resolution: b -> c -> d -> b")
}

func TestResolveWithRecursionLoopSelf(t *testing.T) {
	in := dyn.V(map[string]dyn.Value{
		"a": dyn.V("${a}"),
	})

	_, err := dynvar.Resolve(in, dynvar.DefaultLookup(in))
	assert.ErrorContains(t, err, "cycle detected in field resolution: a -> a")
}

func TestResolveWithStringConcatenation(t *testing.T) {
	in := dyn.V(map[string]dyn.Value{
		"a": dyn.V("a"),
		"b": dyn.V("b"),
		"c": dyn.V("${a}${b}${a}"),
	})

	out, err := dynvar.Resolve(in, dynvar.DefaultLookup(in))
	require.NoError(t, err)

	assert.Equal(t, "a", getByPath(t, out, "a").MustString())
	assert.Equal(t, "b", getByPath(t, out, "b").MustString())
	assert.Equal(t, "aba", getByPath(t, out, "c").MustString())
}

func TestResolveWithEscapedReference(t *testing.T) {
	in := dyn.V(map[string]dyn.Value{
		"a":             dyn.V("A"),
		"escaped_only":  dyn.V("$${a}"),
		"escaped_first": dyn.V("$${a} ${a}"),
		"real_first":    dyn.V("${a} $${a}"),
		"surrounded":    dyn.V("$${a} ${a} $${a}"),
		"other_name":    dyn.V("$${zz} ${a}"),
	})

	out, err := dynvar.Resolve(in, dynvar.DefaultLookup(in))
	require.NoError(t, err)

	// The escape is preserved here; it is removed when the API payload is built.
	assert.Equal(t, "$${a}", getByPath(t, out, "escaped_only").MustString())
	assert.Equal(t, "$${a} A", getByPath(t, out, "escaped_first").MustString())
	assert.Equal(t, "A $${a}", getByPath(t, out, "real_first").MustString())
	assert.Equal(t, "$${a} A $${a}", getByPath(t, out, "surrounded").MustString())
	assert.Equal(t, "$${zz} A", getByPath(t, out, "other_name").MustString())
}

func TestResolveWithTypeInterpolation(t *testing.T) {
	in := dyn.V(map[string]dyn.Value{
		"a":          dyn.V(1),
		"b":          dyn.V(2),
		"c":          dyn.V("${a} ${b}"),
		"float_val":  dyn.V(3.14),
		"bool_true":  dyn.V(true),
		"bool_false": dyn.V(false),
		"time_val":   dyn.V(dyn.MustTime("2024-01-01")),
		"nil_val":    dyn.NilValue,
		// Test interpolation of different types in string templates
		"float_interp":      dyn.V("Value: ${float_val}"),
		"bool_true_interp":  dyn.V("Enabled: ${bool_true}"),
		"bool_false_interp": dyn.V("Disabled: ${bool_false}"),
		"time_interp":       dyn.V("Date: ${time_val}"),
		"nil_interp":        dyn.V("Null: ${nil_val}"),
	})

	out, err := dynvar.Resolve(in, dynvar.DefaultLookup(in))
	require.NoError(t, err)

	// Integer interpolation
	assert.Equal(t, "1 2", getByPath(t, out, "c").MustString())

	// Float interpolation
	assert.Equal(t, "Value: 3.14", getByPath(t, out, "float_interp").MustString())

	// Bool interpolation
	assert.Equal(t, "Enabled: true", getByPath(t, out, "bool_true_interp").MustString())
	assert.Equal(t, "Disabled: false", getByPath(t, out, "bool_false_interp").MustString())

	// Time interpolation should convert to string representation of time.Time
	// Note: time.Time string representation includes timezone info
	timeResult := getByPath(t, out, "time_interp").MustString()
	assert.Contains(t, timeResult, "Date: 2024-01-01")
	assert.Contains(t, timeResult, "00:00:00")

	// Nil interpolation
	assert.Equal(t, "Null: <nil>", getByPath(t, out, "nil_interp").MustString())
}

func TestResolveWithTypeRetentionFailure(t *testing.T) {
	// Test that mapping interpolation fails with an error
	mappingTest := dyn.V(map[string]dyn.Value{
		"mapping": dyn.V(map[string]dyn.Value{"key": dyn.V("value")}),
		"interp":  dyn.V("Config: ${mapping}"),
	})
	_, err := dynvar.Resolve(mappingTest, dynvar.DefaultLookup(mappingTest))
	require.Error(t, err)
	assert.Equal(t, "cannot interpolate non-primitive value of type map into string", err.Error())
}

func TestResolveWithTypeRetention(t *testing.T) {
	in := dyn.V(map[string]dyn.Value{
		"int":            dyn.V(1),
		"int_var":        dyn.V("${int}"),
		"bool_true":      dyn.V(true),
		"bool_true_var":  dyn.V("${bool_true}"),
		"bool_false":     dyn.V(false),
		"bool_false_var": dyn.V("${bool_false}"),
		"float":          dyn.V(1.0),
		"float_var":      dyn.V("${float}"),
		"string":         dyn.V("a"),
		"string_var":     dyn.V("${string}"),
	})

	out, err := dynvar.Resolve(in, dynvar.DefaultLookup(in))
	require.NoError(t, err)

	assert.EqualValues(t, 1, getByPath(t, out, "int").MustInt())
	assert.EqualValues(t, 1, getByPath(t, out, "int_var").MustInt())

	assert.True(t, getByPath(t, out, "bool_true").MustBool())
	assert.True(t, getByPath(t, out, "bool_true_var").MustBool())

	assert.False(t, getByPath(t, out, "bool_false").MustBool())
	assert.False(t, getByPath(t, out, "bool_false_var").MustBool())

	assert.Zero(t, 1.0-getByPath(t, out, "float").MustFloat())
	assert.Zero(t, 1.0-getByPath(t, out, "float_var").MustFloat())

	assert.Equal(t, "a", getByPath(t, out, "string").MustString())
	assert.Equal(t, "a", getByPath(t, out, "string_var").MustString())
}

func TestResolveWithSkip(t *testing.T) {
	in := dyn.V(map[string]dyn.Value{
		"a": dyn.V("a"),
		"b": dyn.V("b"),
		"c": dyn.V("${a}"),
		"d": dyn.V("${b}"),
		"e": dyn.V("${a} ${b}"),
		"f": dyn.V("${b} ${a} ${a} ${b}"),
	})

	fallback := dynvar.DefaultLookup(in)
	ignore := func(path dyn.Path) (dyn.Value, error) {
		// If the variable reference to look up starts with "b", skip it.
		if path.HasPrefix(dyn.NewPath(dyn.Key("b"))) {
			return dyn.InvalidValue, dynvar.ErrSkipResolution
		}
		return fallback(path)
	}

	out, err := dynvar.Resolve(in, ignore)
	require.NoError(t, err)

	assert.Equal(t, "a", getByPath(t, out, "a").MustString())
	assert.Equal(t, "b", getByPath(t, out, "b").MustString())
	assert.Equal(t, "a", getByPath(t, out, "c").MustString())

	// Check that the skipped variable references are not interpolated.
	assert.Equal(t, "${b}", getByPath(t, out, "d").MustString())
	assert.Equal(t, "a ${b}", getByPath(t, out, "e").MustString())
	assert.Equal(t, "${b} a a ${b}", getByPath(t, out, "f").MustString()) //nolint:dupword
}

func TestResolveWithSkipEverything(t *testing.T) {
	in := dyn.V(map[string]dyn.Value{
		"a": dyn.V("a"),
		"b": dyn.V("b"),
		"c": dyn.V("${a}"),
		"d": dyn.V("${b}"),
		"e": dyn.V("${a} ${b}"),
		"f": dyn.V("${b} ${a} ${a} ${b}"),
		"g": dyn.V("${d} ${c} ${c} ${d}"),
	})

	// The call must not replace anything if the lookup function returns ErrSkipResolution.
	out, err := dynvar.Resolve(in, func(path dyn.Path) (dyn.Value, error) {
		return dyn.InvalidValue, dynvar.ErrSkipResolution
	})
	require.NoError(t, err)
	assert.Equal(t, "a", getByPath(t, out, "a").MustString())
	assert.Equal(t, "b", getByPath(t, out, "b").MustString())
	assert.Equal(t, "${a}", getByPath(t, out, "c").MustString())
	assert.Equal(t, "${b}", getByPath(t, out, "d").MustString())
	assert.Equal(t, "${a} ${b}", getByPath(t, out, "e").MustString())
	assert.Equal(t, "${b} ${a} ${a} ${b}", getByPath(t, out, "f").MustString())
	assert.Equal(t, "${d} ${c} ${c} ${d}", getByPath(t, out, "g").MustString())
}

func TestResolveWithInterpolateNewRef(t *testing.T) {
	in := dyn.V(map[string]dyn.Value{
		"a": dyn.V("a"),
		"b": dyn.V("${a}"),
	})

	// The call replaces ${a} with ${foobar} and skips everything else.
	out, err := dynvar.Resolve(in, func(path dyn.Path) (dyn.Value, error) {
		if path.String() == "a" {
			return dyn.V("${foobar}"), nil
		}
		return dyn.InvalidValue, dynvar.ErrSkipResolution
	})

	require.NoError(t, err)
	assert.Equal(t, "a", getByPath(t, out, "a").MustString())
	assert.Equal(t, "${foobar}", getByPath(t, out, "b").MustString())
}

func TestResolveWithInterpolateAliasedRef(t *testing.T) {
	in := dyn.V(map[string]dyn.Value{
		"a": dyn.V("a"),
		"b": dyn.V("${a}"),
		"c": dyn.V("${x}"),
	})

	// The call replaces ${x} with ${b} and skips everything else.
	out, err := dynvar.Resolve(in, func(path dyn.Path) (dyn.Value, error) {
		if path.String() == "x" {
			return dyn.V("${b}"), nil
		}
		return dyn.GetByPath(in, path)
	})

	require.NoError(t, err)
	assert.Equal(t, "a", getByPath(t, out, "a").MustString())
	assert.Equal(t, "a", getByPath(t, out, "b").MustString())
	assert.Equal(t, "a", getByPath(t, out, "c").MustString())
}

func TestResolveIndexedRefs(t *testing.T) {
	in := dyn.V(map[string]dyn.Value{
		"slice": dyn.V([]dyn.Value{dyn.V("a"), dyn.V("b")}),
		"a":     dyn.V("a: ${slice[0]}"),
	})

	out, err := dynvar.Resolve(in, dynvar.DefaultLookup(in))
	require.NoError(t, err)

	assert.Equal(t, "a: a", getByPath(t, out, "a").MustString())
}

func TestResolveIndexedRefsFromMap(t *testing.T) {
	in := dyn.V(map[string]dyn.Value{
		"map": dyn.V(
			map[string]dyn.Value{
				"slice": dyn.V([]dyn.Value{dyn.V("a")}),
			}),
		"a": dyn.V("a: ${map.slice[0]}"),
	})

	out, err := dynvar.Resolve(in, dynvar.DefaultLookup(in))
	require.NoError(t, err)

	assert.Equal(t, "a: a", getByPath(t, out, "a").MustString())
}

func TestResolveMapFieldFromIndexedRefs(t *testing.T) {
	in := dyn.V(map[string]dyn.Value{
		"map": dyn.V(
			map[string]dyn.Value{
				"slice": dyn.V([]dyn.Value{
					dyn.V(map[string]dyn.Value{
						"value": dyn.V("a"),
					}),
				}),
			}),
		"a": dyn.V("a: ${map.slice[0].value}"),
	})

	out, err := dynvar.Resolve(in, dynvar.DefaultLookup(in))
	require.NoError(t, err)

	assert.Equal(t, "a: a", getByPath(t, out, "a").MustString())
}

func TestResolveNestedIndexedRefs(t *testing.T) {
	in := dyn.V(map[string]dyn.Value{
		"slice": dyn.V([]dyn.Value{
			dyn.V([]dyn.Value{dyn.V("a")}),
		}),
		"a": dyn.V("a: ${slice[0][0]}"),
	})

	out, err := dynvar.Resolve(in, dynvar.DefaultLookup(in))
	require.NoError(t, err)

	assert.Equal(t, "a: a", getByPath(t, out, "a").MustString())
}

func TestResolveMapVariable(t *testing.T) {
	in := dyn.V(map[string]dyn.Value{
		"map": dyn.V(map[string]dyn.Value{
			"key1": dyn.V("value1"),
			"key2": dyn.V("value2"),
		}),
		"var": dyn.V("${map}"),
	})

	out, err := dynvar.Resolve(in, dynvar.DefaultLookup(in))
	require.NoError(t, err)

	// Verify that the map variable was interpolated correctly
	mapVal := getByPath(t, out, "var")
	_, ok := mapVal.AsMap()
	require.True(t, ok, "expected map value")

	// Verify the map contents
	assert.Equal(t, "value1", getByPath(t, mapVal, "key1").MustString())
	assert.Equal(t, "value2", getByPath(t, mapVal, "key2").MustString())
}

func TestResolveSequenceVariable(t *testing.T) {
	in := dyn.V(map[string]dyn.Value{
		"seq": dyn.V([]dyn.Value{
			dyn.V("value1"),
			dyn.V("value2"),
		}),
		"var": dyn.V("${seq}"),
	})

	out, err := dynvar.Resolve(in, dynvar.DefaultLookup(in))
	require.NoError(t, err)

	// Verify that the sequence variable was interpolated correctly
	seqVal := getByPath(t, out, "var")
	seq, ok := seqVal.AsSequence()
	require.True(t, ok, "expected sequence value")
	require.Len(t, seq, 2)

	// Verify the sequence contents
	assert.Equal(t, "value1", seq[0].MustString())
	assert.Equal(t, "value2", seq[1].MustString())
}

func TestResolveWithNilHook(t *testing.T) {
	for _, tc := range []struct {
		name   string
		ref    string
		called bool
	}{
		{
			name:   "embedded null",
			ref:    "x=${null}",
			called: true,
		},
		{
			name:   "embedded null through a reference",
			ref:    "x=${alias}",
			called: true,
		},
		{
			name:   "whole-value null",
			ref:    "${null}",
			called: false,
		},
		{
			name:   "embedded string",
			ref:    "x=${str}",
			called: false,
		},
		{
			name:   "embedded integer",
			ref:    "x=${int}",
			called: false,
		},
		{
			name:   "embedded bool",
			ref:    "x=${bool}",
			called: false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := dyn.V(map[string]dyn.Value{
				"null":  dyn.NilValue,
				"alias": dyn.V("${null}"),
				"str":   dyn.V("s"),
				"int":   dyn.V(1),
				"bool":  dyn.V(true),
				"out":   dyn.V(tc.ref),
			})
			called := false
			_, err := dynvar.ResolveWithNilHook(in, dynvar.DefaultLookup(in), func() { called = true })
			require.NoError(t, err)
			assert.Equal(t, tc.called, called)
		})
	}
}
