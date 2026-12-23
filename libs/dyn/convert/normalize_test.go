package convert

import (
	"testing"

	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/dynassert"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNormalizeStruct(t *testing.T) {
	type Tmp struct {
		Foo string `json:"foo"`
		Bar string `json:"bar"`
	}

	var typ Tmp
	vin := dyn.V(map[string]dyn.Value{
		"foo": dyn.V("bar"),
		"bar": dyn.V("baz"),
	})

	vout, diags := Normalize(typ, vin)
	assert.Empty(t, diags)
	assert.Equal(t, vin, vout)
}

func TestNormalizeStructElementDiagnostic(t *testing.T) {
	type Tmp struct {
		Foo string `json:"foo"`
		Bar string `json:"bar"`
	}

	var typ Tmp
	vin := dyn.V(map[string]dyn.Value{
		"foo": dyn.V("bar"),
		"bar": dyn.V(map[string]dyn.Value{"an": dyn.V("error")}),
	})

	vout, diags := Normalize(typ, vin)
	assert.Len(t, diags, 1)
	assert.Equal(t, diag.Diagnostic{
		Severity:  diag.Warning,
		Summary:   `expected string, found map`,
		Locations: []diag.Location{{}},
		Paths:     structpath.NewPathSlice("bar"),
	}, diags[0])

	// Elements that encounter an error during normalization are dropped.
	assert.Equal(t, map[string]any{
		"foo": "bar",
	}, vout.AsAny())
}

func TestNormalizeStructUnknownField(t *testing.T) {
	type Tmp struct {
		Foo string `json:"foo"`
	}

	var typ Tmp

	m := dyn.NewMapping()
	m.SetLoc("foo", nil, dyn.V("val-foo"))

	// Set the unknown field, with location information.
	m.SetLoc("bar", []diag.Location{
		{File: "hello.yaml", Line: 1, Column: 1},
		{File: "world.yaml", Line: 2, Column: 2},
	}, dyn.V("var-bar"))

	vin := dyn.V(m)

	vout, diags := Normalize(typ, vin)
	assert.Len(t, diags, 1)
	assert.Equal(t, diag.Diagnostic{
		Severity: diag.Warning,
		Summary:  `unknown field: bar`,
		// Assert location of the unknown field is included in the diagnostic.
		Locations: []diag.Location{
			{File: "hello.yaml", Line: 1, Column: 1},
			{File: "world.yaml", Line: 2, Column: 2},
		},
		Paths: dyn.ToStructPaths(dyn.EmptyPath),
	}, diags[0])

	// The field that can be mapped to the struct field is retained.
	assert.Equal(t, map[string]any{
		"foo": "val-foo",
	}, vout.AsAny())
}

func TestNormalizeStructNil(t *testing.T) {
	type Tmp struct {
		Foo string `json:"foo"`
	}

	var typ Tmp
	vin := dyn.NilValue
	vout, err := Normalize(typ, vin)
	assert.Empty(t, err)
	assert.Equal(t, vin, vout)
}

func TestNormalizeStructError(t *testing.T) {
	type Tmp struct {
		Foo string `json:"foo"`
	}

	var typ Tmp
	vin := dyn.V("string")
	_, err := Normalize(typ, vin)
	assert.Len(t, err, 1)
	assert.Equal(t, diag.Diagnostic{
		Severity:  diag.Warning,
		Summary:   `expected map, found string`,
		Locations: []diag.Location{vin.Get("foo").Location()},
		Paths:     dyn.ToStructPaths(dyn.EmptyPath),
	}, err[0])
}

func TestNormalizeStructNestedError(t *testing.T) {
	type Nested struct {
		F1 int `json:"f1"`
		F2 int `json:"f2"`
	}
	type Tmp struct {
		Foo Nested `json:"foo"`
		Bar Nested `json:"bar"`
	}

	var typ Tmp
	vin := dyn.V(map[string]dyn.Value{
		"foo": dyn.V(map[string]dyn.Value{
			"f1": dyn.V("error"),
			"f2": dyn.V(1),
		}),
		"bar": dyn.V(map[string]dyn.Value{
			"f1": dyn.V(1),
			"f2": dyn.V("error"),
		}),
	})
	vout, err := Normalize(typ, vin)
	assert.Len(t, err, 2)

	// Verify that valid fields are retained.
	dynassert.Equal(t,
		dyn.V(map[string]dyn.Value{
			"foo": dyn.V(map[string]dyn.Value{
				"f2": dyn.V(int64(1)),
			}),
			"bar": dyn.V(map[string]dyn.Value{
				"f1": dyn.V(int64(1)),
			}),
		}),
		vout,
	)
}

func TestNormalizeStructIncludeMissingFields(t *testing.T) {
	type Nested struct {
		String string `json:"string"`
	}

	type Tmp struct {
		// Verify that fields that are already set in the dynamic value are not overridden.
		Existing string `json:"existing"`

		// Verify that structs are recursively normalized if not set.
		Nested Nested  `json:"nested"`
		Ptr    *Nested `json:"ptr"`

		// Verify that containers are also zero-initialized if not set.
		Map   map[string]string `json:"map"`
		Slice []string          `json:"slice"`

		// Verify that primitive types are zero-initialized if not set.
		String string  `json:"string"`
		Bool   bool    `json:"bool"`
		Int    int     `json:"int"`
		Float  float64 `json:"float"`
	}

	var typ Tmp
	vin := dyn.V(map[string]dyn.Value{
		"existing": dyn.V("already set"),
	})
	vout, err := Normalize(typ, vin, IncludeMissingFields)
	assert.Empty(t, err)
	dynassert.Equal(t, dyn.V(map[string]dyn.Value{
		"existing": dyn.V("already set"),
		"nested": dyn.V(map[string]dyn.Value{
			"string": dyn.V(""),
		}),
		"ptr": dyn.V(map[string]dyn.Value{
			"string": dyn.V(""),
		}),
		"map":    dyn.V(map[string]dyn.Value{}),
		"slice":  dyn.V([]dyn.Value{}),
		"string": dyn.V(""),
		"bool":   dyn.V(false),
		"int":    dyn.V(int64(0)),
		"float":  dyn.V(float64(0)),
	}), vout)
}

func TestNormalizeStructIncludeMissingFieldsOnRecursiveType(t *testing.T) {
	type Tmp struct {
		// Verify that structs are recursively normalized if not set.
		Ptr *Tmp `json:"ptr"`

		// Verify that primitive types are zero-initialized if not set.
		String string `json:"string"`
	}

	var typ Tmp
	vin := dyn.V(map[string]dyn.Value{
		"ptr": dyn.V(map[string]dyn.Value{
			"ptr": dyn.V(map[string]dyn.Value{
				"string": dyn.V("already set"),
			}),
		}),
	})
	vout, err := Normalize(typ, vin, IncludeMissingFields)
	assert.Empty(t, err)
	dynassert.Equal(t, dyn.V(map[string]dyn.Value{
		"ptr": dyn.V(map[string]dyn.Value{
			"ptr": dyn.V(map[string]dyn.Value{
				// Note: the ptr field is not zero-initialized because that would recurse.
				"string": dyn.V("already set"),
			}),
			"string": dyn.V(""),
		}),
		"string": dyn.V(""),
	}), vout)
}

func TestNormalizeStructVariableReference(t *testing.T) {
	type Tmp struct {
		Foo string `json:"foo"`
	}

	var typ Tmp
	vin := dyn.NewValue("${var.foo}", []diag.Location{{File: "file", Line: 1, Column: 1}})
	vout, err := Normalize(typ, vin)
	assert.Empty(t, err)
	assert.Equal(t, vin, vout)
}

func TestNormalizeStructRandomStringError(t *testing.T) {
	type Tmp struct {
		Foo string `json:"foo"`
	}

	var typ Tmp
	vin := dyn.NewValue("var foo", []diag.Location{{File: "file", Line: 1, Column: 1}})
	_, err := Normalize(typ, vin)
	assert.Len(t, err, 1)
	assert.Equal(t, diag.Diagnostic{
		Severity:  diag.Warning,
		Summary:   `expected map, found string`,
		Locations: []diag.Location{vin.Location()},
		Paths:     dyn.ToStructPaths(dyn.EmptyPath),
	}, err[0])
}

func TestNormalizeStructIntError(t *testing.T) {
	type Tmp struct {
		Foo string `json:"foo"`
	}

	var typ Tmp
	vin := dyn.NewValue(1, []diag.Location{{File: "file", Line: 1, Column: 1}})
	_, err := Normalize(typ, vin)
	assert.Len(t, err, 1)
	assert.Equal(t, diag.Diagnostic{
		Severity:  diag.Warning,
		Summary:   `expected map, found int`,
		Locations: []diag.Location{vin.Location()},
		Paths:     dyn.ToStructPaths(dyn.EmptyPath),
	}, err[0])
}

func TestNormalizeMap(t *testing.T) {
	var typ map[string]string
	vin := dyn.V(map[string]dyn.Value{
		"foo": dyn.V("bar"),
		"bar": dyn.V("baz"),
	})

	vout, err := Normalize(typ, vin)
	assert.Empty(t, err)
	assert.Equal(t, vin, vout)
}

func TestNormalizeMapElementDiagnostic(t *testing.T) {
	var typ map[string]string
	vin := dyn.V(map[string]dyn.Value{
		"foo": dyn.V("bar"),
		"bar": dyn.V(map[string]dyn.Value{"an": dyn.V("error")}),
	})

	vout, err := Normalize(typ, vin)
	assert.Len(t, err, 1)
	assert.Equal(t, diag.Diagnostic{
		Severity:  diag.Warning,
		Summary:   `expected string, found map`,
		Locations: []diag.Location{{}},
		Paths:     structpath.NewPathSlice("bar"),
	}, err[0])

	// Elements that encounter an error during normalization are dropped.
	assert.Equal(t, map[string]any{
		"foo": "bar",
	}, vout.AsAny())
}

func TestNormalizeMapNil(t *testing.T) {
	var typ map[string]string
	vin := dyn.NilValue
	vout, err := Normalize(typ, vin)
	assert.Empty(t, err)
	assert.Equal(t, vin, vout)
}

func TestNormalizeMapError(t *testing.T) {
	var typ map[string]string
	vin := dyn.V("string")
	_, err := Normalize(typ, vin)
	assert.Len(t, err, 1)
	assert.Equal(t, diag.Diagnostic{
		Severity:  diag.Warning,
		Summary:   `expected map, found string`,
		Locations: []diag.Location{vin.Location()},
		Paths:     dyn.ToStructPaths(dyn.EmptyPath),
	}, err[0])
}

func TestNormalizeMapNestedError(t *testing.T) {
	type Nested struct {
		F1 int `json:"f1"`
		F2 int `json:"f2"`
	}

	var typ map[string]Nested
	vin := dyn.V(map[string]dyn.Value{
		"foo": dyn.V(map[string]dyn.Value{
			"f1": dyn.V("error"),
			"f2": dyn.V(1),
		}),
		"bar": dyn.V(map[string]dyn.Value{
			"f1": dyn.V(1),
			"f2": dyn.V("error"),
		}),
	})
	vout, err := Normalize(typ, vin)
	assert.Len(t, err, 2)

	// Verify that valid fields are retained.
	dynassert.Equal(t,
		dyn.V(map[string]dyn.Value{
			"foo": dyn.V(map[string]dyn.Value{
				"f2": dyn.V(int64(1)),
			}),
			"bar": dyn.V(map[string]dyn.Value{
				"f1": dyn.V(int64(1)),
			}),
		}),
		vout,
	)
}

func TestNormalizeMapVariableReference(t *testing.T) {
	var typ map[string]string
	vin := dyn.NewValue("${var.foo}", []diag.Location{{File: "file", Line: 1, Column: 1}})
	vout, err := Normalize(typ, vin)
	assert.Empty(t, err)
	assert.Equal(t, vin, vout)
}

func TestNormalizeMapRandomStringError(t *testing.T) {
	var typ map[string]string
	vin := dyn.NewValue("var foo", []diag.Location{{File: "file", Line: 1, Column: 1}})
	_, err := Normalize(typ, vin)
	assert.Len(t, err, 1)
	assert.Equal(t, diag.Diagnostic{
		Severity:  diag.Warning,
		Summary:   `expected map, found string`,
		Locations: []diag.Location{vin.Location()},
		Paths:     dyn.ToStructPaths(dyn.EmptyPath),
	}, err[0])
}

func TestNormalizeMapIntError(t *testing.T) {
	var typ map[string]string
	vin := dyn.NewValue(1, []diag.Location{{File: "file", Line: 1, Column: 1}})
	_, err := Normalize(typ, vin)
	assert.Len(t, err, 1)
	assert.Equal(t, diag.Diagnostic{
		Severity:  diag.Warning,
		Summary:   `expected map, found int`,
		Locations: []diag.Location{vin.Location()},
		Paths:     dyn.ToStructPaths(dyn.EmptyPath),
	}, err[0])
}

func TestNormalizeSlice(t *testing.T) {
	var typ []string
	vin := dyn.V([]dyn.Value{
		dyn.V("foo"),
		dyn.V("bar"),
	})

	vout, err := Normalize(typ, vin)
	assert.Empty(t, err)
	assert.Equal(t, vin, vout)
}

func TestNormalizeSliceElementDiagnostic(t *testing.T) {
	var typ []string
	vin := dyn.V([]dyn.Value{
		dyn.V("foo"),
		dyn.V("bar"),
		dyn.V(map[string]dyn.Value{"an": dyn.V("error")}),
	})

	vout, err := Normalize(typ, vin)
	assert.Len(t, err, 1)
	assert.Equal(t, diag.Diagnostic{
		Severity:  diag.Warning,
		Summary:   `expected string, found map`,
		Locations: []diag.Location{{}},
		Paths:     []*structpath.PathNode{structpath.NewIndex(nil, 2)},
	}, err[0])

	// Elements that encounter an error during normalization are dropped.
	assert.Equal(t, []any{"foo", "bar"}, vout.AsAny())
}

func TestNormalizeSliceDiagnosticsNameIndexAsWritten(t *testing.T) {
	var typ []string
	bad := dyn.V(map[string]dyn.Value{"an": dyn.V("error")})
	vin := dyn.V([]dyn.Value{dyn.V("foo"), bad, bad, dyn.V("bar"), bad})

	vout, err := Normalize(typ, vin)
	require.Len(t, err, 3)
	assert.Equal(t, structpath.NewIndex(nil, 1), err[0].Paths[0])
	assert.Equal(t, structpath.NewIndex(nil, 2), err[1].Paths[0])
	assert.Equal(t, structpath.NewIndex(nil, 4), err[2].Paths[0])
	assert.Equal(t, []any{"foo", "bar"}, vout.AsAny())
}

func TestNormalizeSliceNil(t *testing.T) {
	var typ []string
	vin := dyn.NilValue
	vout, err := Normalize(typ, vin)
	assert.Empty(t, err)
	assert.Equal(t, vin, vout)
}

func TestNormalizeSliceError(t *testing.T) {
	var typ []string
	vin := dyn.V("string")
	_, err := Normalize(typ, vin)
	assert.Len(t, err, 1)
	assert.Equal(t, diag.Diagnostic{
		Severity:  diag.Warning,
		Summary:   `expected sequence, found string`,
		Locations: []diag.Location{vin.Location()},
		Paths:     dyn.ToStructPaths(dyn.EmptyPath),
	}, err[0])
}

func TestNormalizeSliceNestedError(t *testing.T) {
	type Nested struct {
		F1 int `json:"f1"`
		F2 int `json:"f2"`
	}

	var typ []Nested
	vin := dyn.V([]dyn.Value{
		dyn.V(map[string]dyn.Value{
			"f1": dyn.V("error"),
			"f2": dyn.V(1),
		}),
		dyn.V(map[string]dyn.Value{
			"f1": dyn.V(1),
			"f2": dyn.V("error"),
		}),
	})
	vout, err := Normalize(typ, vin)
	assert.Len(t, err, 2)

	// Verify that valid fields are retained.
	dynassert.Equal(t,
		dyn.V([]dyn.Value{
			dyn.V(map[string]dyn.Value{
				"f2": dyn.V(int64(1)),
			}),
			dyn.V(map[string]dyn.Value{
				"f1": dyn.V(int64(1)),
			}),
		}),
		vout,
	)
}

func TestNormalizeSliceVariableReference(t *testing.T) {
	var typ []string
	vin := dyn.NewValue("${var.foo}", []diag.Location{{File: "file", Line: 1, Column: 1}})
	vout, err := Normalize(typ, vin)
	assert.Empty(t, err)
	assert.Equal(t, vin, vout)
}

func TestNormalizeSliceRandomStringError(t *testing.T) {
	var typ []string
	vin := dyn.NewValue("var foo", []diag.Location{{File: "file", Line: 1, Column: 1}})
	_, err := Normalize(typ, vin)
	assert.Len(t, err, 1)
	assert.Equal(t, diag.Diagnostic{
		Severity:  diag.Warning,
		Summary:   `expected sequence, found string`,
		Locations: []diag.Location{vin.Location()},
		Paths:     dyn.ToStructPaths(dyn.EmptyPath),
	}, err[0])
}

func TestNormalizeSliceIntError(t *testing.T) {
	var typ []string
	vin := dyn.NewValue(1, []diag.Location{{File: "file", Line: 1, Column: 1}})
	_, err := Normalize(typ, vin)
	assert.Len(t, err, 1)
	assert.Equal(t, diag.Diagnostic{
		Severity:  diag.Warning,
		Summary:   `expected sequence, found int`,
		Locations: []diag.Location{vin.Location()},
		Paths:     dyn.ToStructPaths(dyn.EmptyPath),
	}, err[0])
}

func TestNormalizeString(t *testing.T) {
	var typ string
	vin := dyn.V("string")
	vout, err := Normalize(&typ, vin)
	assert.Empty(t, err)
	assert.Equal(t, vin, vout)
}

func TestNormalizeStringNil(t *testing.T) {
	var typ string
	vin := dyn.NewValue(nil, []diag.Location{{File: "file", Line: 1, Column: 1}})
	_, err := Normalize(&typ, vin)
	assert.Len(t, err, 1)
	assert.Equal(t, diag.Diagnostic{
		Severity:  diag.Warning,
		Summary:   `expected a string value, found null`,
		Locations: []diag.Location{vin.Location()},
		Paths:     dyn.ToStructPaths(dyn.EmptyPath),
	}, err[0])
}

func TestNormalizeStringFromBool(t *testing.T) {
	var typ string
	vin := dyn.NewValue(true, []diag.Location{{File: "file", Line: 1, Column: 1}})
	vout, err := Normalize(&typ, vin)
	assert.Empty(t, err)
	assert.Equal(t, dyn.NewValue("true", vin.Locations()), vout)
}

func TestNormalizeStringFromInt(t *testing.T) {
	var typ string
	vin := dyn.NewValue(123, []diag.Location{{File: "file", Line: 1, Column: 1}})
	vout, err := Normalize(&typ, vin)
	assert.Empty(t, err)
	assert.Equal(t, dyn.NewValue("123", vin.Locations()), vout)
}

func TestNormalizeStringFromFloat(t *testing.T) {
	var typ string
	vin := dyn.NewValue(1.20, []diag.Location{{File: "file", Line: 1, Column: 1}})
	vout, err := Normalize(&typ, vin)
	assert.Empty(t, err)
	assert.Equal(t, dyn.NewValue("1.2", vin.Locations()), vout)
}

func TestNormalizeStringFromSourceText(t *testing.T) {
	var typ string
	vin := dyn.NewValue(1.1, []diag.Location{{File: "file", Line: 1, Column: 1}}).WithSourceText("1.10")
	vout, err := Normalize(&typ, vin)
	assert.Empty(t, err)
	assert.Equal(t, dyn.NewValue("1.10", vin.Locations()).WithLegacyText("1.1"), vout)
	legacy, ok := vout.LegacyText()
	assert.True(t, ok)
	assert.Equal(t, "1.1", legacy)
}

func TestNormalizeStringFromSourceTextEqualToFormatted(t *testing.T) {
	var typ string
	vout, err := Normalize(&typ, dyn.V(42).WithSourceText("42"))
	assert.Empty(t, err)
	assert.Equal(t, "42", vout.MustString())
	_, ok := vout.LegacyText()
	assert.False(t, ok)
}

func TestNormalizeStringKeepsLegacyText(t *testing.T) {
	var typ string
	vout, err := Normalize(&typ, dyn.V("0042").WithLegacyText("42"))
	assert.Empty(t, err)
	legacy, ok := vout.LegacyText()
	assert.True(t, ok)
	assert.Equal(t, "42", legacy)
}

func TestNormalizeIntIgnoresSourceText(t *testing.T) {
	var typ int
	vin := dyn.V(42).WithSourceText("0042")
	vout, err := Normalize(&typ, vin)
	assert.Empty(t, err)
	assert.Equal(t, int64(42), vout.MustInt())
	_, ok := vout.SourceText()
	assert.False(t, ok)
}

func TestNormalizeStringFromTime(t *testing.T) {
	var typ string
	vin := dyn.NewValue(dyn.MustTime("2024-08-29"), []diag.Location{{File: "file", Line: 1, Column: 1}})
	vout, err := Normalize(&typ, vin)
	assert.Empty(t, err)
	assert.Equal(t, dyn.NewValue("2024-08-29", vin.Locations()), vout)
}

func TestNormalizeStringError(t *testing.T) {
	var typ string
	vin := dyn.V(map[string]dyn.Value{"an": dyn.V("error")})
	_, err := Normalize(&typ, vin)
	assert.Len(t, err, 1)
	assert.Equal(t, diag.Diagnostic{
		Severity:  diag.Warning,
		Summary:   `expected string, found map`,
		Locations: []diag.Location{{}},
		Paths:     dyn.ToStructPaths(dyn.EmptyPath),
	}, err[0])
}

func TestNormalizeBool(t *testing.T) {
	var typ bool
	vin := dyn.V(true)
	vout, err := Normalize(&typ, vin)
	assert.Empty(t, err)
	assert.Equal(t, dyn.V(true), vout)
}

func TestNormalizeBoolNil(t *testing.T) {
	var typ bool
	vin := dyn.NewValue(nil, []diag.Location{{File: "file", Line: 1, Column: 1}})
	_, err := Normalize(&typ, vin)
	assert.Len(t, err, 1)
	assert.Equal(t, diag.Diagnostic{
		Severity:  diag.Warning,
		Summary:   `expected a bool value, found null`,
		Locations: []diag.Location{vin.Location()},
		Paths:     dyn.ToStructPaths(dyn.EmptyPath),
	}, err[0])
}

func TestNormalizeBoolFromString(t *testing.T) {
	var typ bool

	for _, c := range []struct {
		Input  string
		Output bool
	}{
		{"true", true},
		{"false", false},
		{"True", true},
		{"False", false},
		{"TRUE", true},
		{"FALSE", false},
		{"Y", true},
		{"N", false},
		{"on", true},
		{"off", false},
	} {
		vin := dyn.V(c.Input)
		vout, err := Normalize(&typ, vin)
		assert.Empty(t, err)
		assert.Equal(t, dyn.V(c.Output), vout)
	}
}

func TestNormalizeBoolFromStringVariableReference(t *testing.T) {
	var typ bool
	vin := dyn.V("${var.foo}")
	vout, err := Normalize(&typ, vin)
	assert.Empty(t, err)
	assert.Equal(t, vin, vout)
}

func TestNormalizeBoolFromStringError(t *testing.T) {
	var typ bool
	vin := dyn.V("abc")
	_, err := Normalize(&typ, vin)
	assert.Len(t, err, 1)
	assert.Equal(t, diag.Diagnostic{
		Severity:  diag.Warning,
		Summary:   `expected bool, found string`,
		Locations: []diag.Location{vin.Location()},
		Paths:     dyn.ToStructPaths(dyn.EmptyPath),
	}, err[0])
}

func TestNormalizeBoolError(t *testing.T) {
	var typ bool
	vin := dyn.V(map[string]dyn.Value{"an": dyn.V("error")})
	_, err := Normalize(&typ, vin)
	assert.Len(t, err, 1)
	assert.Equal(t, diag.Diagnostic{
		Severity:  diag.Warning,
		Summary:   `expected bool, found map`,
		Locations: []diag.Location{{}},
		Paths:     dyn.ToStructPaths(dyn.EmptyPath),
	}, err[0])
}

func TestNormalizeInt(t *testing.T) {
	var typ int
	vin := dyn.V(123)
	vout, err := Normalize(&typ, vin)
	assert.Empty(t, err)
	assert.Equal(t, dyn.V(int64(123)), vout)
}

func TestNormalizeIntNil(t *testing.T) {
	var typ int
	vin := dyn.NewValue(nil, []diag.Location{{File: "file", Line: 1, Column: 1}})
	_, err := Normalize(&typ, vin)
	assert.Len(t, err, 1)
	assert.Equal(t, diag.Diagnostic{
		Severity:  diag.Warning,
		Summary:   `expected a int value, found null`,
		Locations: []diag.Location{vin.Location()},
		Paths:     dyn.ToStructPaths(dyn.EmptyPath),
	}, err[0])
}

func TestNormalizeIntFromFloat(t *testing.T) {
	var typ int
	vin := dyn.V(float64(1.0))
	vout, err := Normalize(&typ, vin)
	assert.Empty(t, err)
	assert.Equal(t, dyn.V(int64(1)), vout)
}

func TestNormalizeIntFromFloatError(t *testing.T) {
	var typ int
	vin := dyn.V(1.5)
	_, err := Normalize(&typ, vin)
	assert.Len(t, err, 1)
	assert.Equal(t, diag.Diagnostic{
		Severity:  diag.Warning,
		Summary:   `cannot accurately represent "1.5" as integer due to precision loss`,
		Locations: []diag.Location{vin.Location()},
		Paths:     dyn.ToStructPaths(dyn.EmptyPath),
	}, err[0])
}

func TestNormalizeIntFromString(t *testing.T) {
	var typ int
	vin := dyn.V("123")
	vout, err := Normalize(&typ, vin)
	assert.Empty(t, err)
	assert.Equal(t, dyn.V(int64(123)), vout)
}

func TestNormalizeIntFromStringVariableReference(t *testing.T) {
	var typ int
	vin := dyn.V("${var.foo}")
	vout, err := Normalize(&typ, vin)
	assert.Empty(t, err)
	assert.Equal(t, vin, vout)
}

func TestNormalizeIntFromStringError(t *testing.T) {
	var typ int
	vin := dyn.V("abc")
	_, err := Normalize(&typ, vin)
	assert.Len(t, err, 1)
	assert.Equal(t, diag.Diagnostic{
		Severity:  diag.Warning,
		Summary:   `cannot parse "abc" as an integer`,
		Locations: []diag.Location{vin.Location()},
		Paths:     dyn.ToStructPaths(dyn.EmptyPath),
	}, err[0])
}

func TestNormalizeIntError(t *testing.T) {
	var typ int
	vin := dyn.V(map[string]dyn.Value{"an": dyn.V("error")})
	_, err := Normalize(&typ, vin)
	assert.Len(t, err, 1)
	assert.Equal(t, diag.Diagnostic{
		Severity:  diag.Warning,
		Summary:   `expected int, found map`,
		Locations: []diag.Location{{}},
		Paths:     dyn.ToStructPaths(dyn.EmptyPath),
	}, err[0])
}

func TestNormalizeFloat(t *testing.T) {
	var typ float64
	vin := dyn.V(1.2)
	vout, err := Normalize(&typ, vin)
	assert.Empty(t, err)
	assert.Equal(t, dyn.V(1.2), vout)
}

func TestNormalizeFloatNil(t *testing.T) {
	var typ float64
	vin := dyn.NewValue(nil, []diag.Location{{File: "file", Line: 1, Column: 1}})
	_, err := Normalize(&typ, vin)
	assert.Len(t, err, 1)
	assert.Equal(t, diag.Diagnostic{
		Severity:  diag.Warning,
		Summary:   `expected a float value, found null`,
		Locations: []diag.Location{vin.Location()},
		Paths:     dyn.ToStructPaths(dyn.EmptyPath),
	}, err[0])
}

func TestNormalizeFloatFromInt(t *testing.T) {
	var typ float64

	// Maximum safe integer that can be accurately represented as a float.
	vin := dyn.V(int64(9007199254740992))
	vout, err := Normalize(&typ, vin)
	assert.Empty(t, err)
	assert.Equal(t, dyn.V(float64(9007199254740992)), vout)
}

func TestNormalizeFloatFromIntError(t *testing.T) {
	var typ float64

	// Minimum integer that cannot be accurately represented as a float.
	vin := dyn.V(9007199254740992 + 1)
	_, err := Normalize(&typ, vin)
	assert.Len(t, err, 1)
	assert.Equal(t, diag.Diagnostic{
		Severity:  diag.Warning,
		Summary:   `cannot accurately represent "9007199254740993" as floating point number due to precision loss`,
		Locations: []diag.Location{vin.Location()},
		Paths:     dyn.ToStructPaths(dyn.EmptyPath),
	}, err[0])
}

func TestNormalizeFloatFromString(t *testing.T) {
	var typ float64
	vin := dyn.V("1.2")
	vout, err := Normalize(&typ, vin)
	assert.Empty(t, err)
	assert.Equal(t, dyn.V(1.2), vout)
}

func TestNormalizeFloatFromStringVariableReference(t *testing.T) {
	var typ float64
	vin := dyn.V("${var.foo}")
	vout, err := Normalize(&typ, vin)
	assert.Empty(t, err)
	assert.Equal(t, vin, vout)
}

func TestNormalizeFloatFromStringError(t *testing.T) {
	var typ float64
	vin := dyn.V("abc")
	_, err := Normalize(&typ, vin)
	assert.Len(t, err, 1)
	assert.Equal(t, diag.Diagnostic{
		Severity:  diag.Warning,
		Summary:   `cannot parse "abc" as a floating point number`,
		Locations: []diag.Location{vin.Location()},
		Paths:     dyn.ToStructPaths(dyn.EmptyPath),
	}, err[0])
}

func TestNormalizeFloatError(t *testing.T) {
	var typ float64
	vin := dyn.V(map[string]dyn.Value{"an": dyn.V("error")})
	_, err := Normalize(&typ, vin)
	assert.Len(t, err, 1)
	assert.Equal(t, diag.Diagnostic{
		Severity:  diag.Warning,
		Summary:   `expected float, found map`,
		Locations: []diag.Location{{}},
		Paths:     dyn.ToStructPaths(dyn.EmptyPath),
	}, err[0])
}

func TestNormalizeAnchors(t *testing.T) {
	type Tmp struct {
		Foo string `json:"foo"`
	}

	var typ Tmp
	vin := dyn.V(map[string]dyn.Value{
		"foo":    dyn.V("bar"),
		"anchor": dyn.V("anchor").MarkAnchor(),
	})

	vout, err := Normalize(typ, vin)
	assert.Empty(t, err)

	// The field that can be mapped to the struct field is retained.
	assert.Equal(t, map[string]any{
		"foo": "bar",
	}, vout.AsAny())
}

func TestNormalizeAnchorContainers(t *testing.T) {
	type Tmp struct {
		Foo string `json:"foo"`
	}

	anchor := func() dyn.Value {
		return dyn.V(map[string]dyn.Value{"name": dyn.V("x")}).MarkAnchor()
	}

	tcases := []struct {
		name     string
		value    dyn.Value
		wantWarn bool
	}{
		{
			name:     "list of anchors",
			value:    dyn.V([]dyn.Value{anchor(), anchor()}),
			wantWarn: false,
		},
		{
			name: "map of anchors",
			value: dyn.V(map[string]dyn.Value{
				"a": anchor(),
				"b": anchor(),
			}),
			wantWarn: false,
		},
		{
			name:     "nested list of anchors",
			value:    dyn.V([]dyn.Value{dyn.V([]dyn.Value{anchor()})}),
			wantWarn: false,
		},
		{
			name:     "list with a non-anchor element",
			value:    dyn.V([]dyn.Value{anchor(), dyn.V(map[string]dyn.Value{"name": dyn.V("x")})}),
			wantWarn: true,
		},
		{
			name:     "empty list",
			value:    dyn.V([]dyn.Value{}),
			wantWarn: true,
		},
		{
			name:     "empty map",
			value:    dyn.V(map[string]dyn.Value{}),
			wantWarn: true,
		},
	}

	for _, tc := range tcases {
		t.Run(tc.name, func(t *testing.T) {
			var typ Tmp
			vin := dyn.V(map[string]dyn.Value{
				"foo":   dyn.V("bar"),
				"thing": tc.value,
			})

			vout, diags := Normalize(typ, vin)
			if tc.wantWarn {
				assert.Len(t, diags, 1)
				assert.Equal(t, "unknown field: thing", diags[0].Summary)
			} else {
				assert.Empty(t, diags)
			}

			// The unknown field is never retained regardless of the warning.
			assert.Equal(t, map[string]any{
				"foo": "bar",
			}, vout.AsAny())
		})
	}
}

func TestNormalizeAnyFromSlice(t *testing.T) {
	var typ any
	v1 := dyn.NewValue(1, []diag.Location{{File: "file", Line: 1, Column: 1}})
	v2 := dyn.NewValue(2, []diag.Location{{File: "file", Line: 1, Column: 1}})
	vin := dyn.NewValue([]dyn.Value{v1, v2}, []diag.Location{{File: "file", Line: 1, Column: 1}})
	vout, err := Normalize(&typ, vin)
	assert.Empty(t, err)
	assert.Equal(t, dyn.NewValue([]dyn.Value{v1, v2}, []diag.Location{{File: "file", Line: 1, Column: 1}}), vout)
}

func TestNormalizeAnyFromString(t *testing.T) {
	var typ any
	vin := dyn.NewValue("string", []diag.Location{{File: "file", Line: 1, Column: 1}})
	vout, err := Normalize(&typ, vin)
	assert.Empty(t, err)
	assert.Equal(t, dyn.NewValue("string", []diag.Location{{File: "file", Line: 1, Column: 1}}), vout)
}

func TestNormalizeAnyFromBool(t *testing.T) {
	var typ any
	vin := dyn.NewValue(false, []diag.Location{{File: "file", Line: 1, Column: 1}})
	vout, err := Normalize(&typ, vin)
	assert.Empty(t, err)
	assert.Equal(t, dyn.NewValue(false, []diag.Location{{File: "file", Line: 1, Column: 1}}), vout)
}

func TestNormalizeAnyFromInt(t *testing.T) {
	var typ any
	vin := dyn.NewValue(10, []diag.Location{{File: "file", Line: 1, Column: 1}})
	vout, err := Normalize(&typ, vin)
	assert.Empty(t, err)
	assert.Equal(t, dyn.NewValue(10, []diag.Location{{File: "file", Line: 1, Column: 1}}), vout)
}

func TestNormalizeAnyFromTime(t *testing.T) {
	var typ any
	vin := dyn.NewValue(dyn.MustTime("2024-08-29"), []diag.Location{{File: "file", Line: 1, Column: 1}})
	vout, err := Normalize(&typ, vin)
	assert.Empty(t, err)
	assert.Equal(t, dyn.NewValue("2024-08-29", vin.Locations()), vout)
}

func TestNormalizeAnyFromNestedTime(t *testing.T) {
	var typ any
	loc := []diag.Location{{File: "file", Line: 1, Column: 1}}
	vin := dyn.V(map[string]dyn.Value{
		"created": dyn.NewValue(dyn.MustTime("2024-08-29"), loc),
		"list":    dyn.V([]dyn.Value{dyn.NewValue(dyn.MustTime("2024-08-30"), loc)}),
	})
	vout, err := Normalize(&typ, vin)
	assert.Empty(t, err)
	assert.Equal(t, dyn.NewValue("2024-08-29", loc), vout.Get("created"))
	assert.Equal(t, dyn.NewValue("2024-08-30", loc), vout.Get("list").Index(0))
}

func TestNormalizeStructDropEmptyStrings(t *testing.T) {
	type Tmp struct {
		// Optional: dropped when empty.
		Opt string `json:"opt,omitempty"`
		// Required (no omitempty): kept even when empty.
		Req string `json:"req"`
	}

	vin := dyn.V(map[string]dyn.Value{
		"opt": dyn.V(""),
		"req": dyn.V(""),
	})

	vout, diags := Normalize(Tmp{}, vin, DropEmptyStrings)
	assert.Empty(t, diags)

	_, hasOpt := vout.MustMap().Get(dyn.V("opt"))
	assert.False(t, hasOpt, "empty omitempty string should be dropped")
	req, hasReq := vout.MustMap().Get(dyn.V("req"))
	assert.True(t, hasReq, "empty non-omitempty string should be kept")
	assert.Empty(t, req.MustString())
}

func TestNormalizeStructDropEmptyStringsKeepsNonEmpty(t *testing.T) {
	type Tmp struct {
		Opt string `json:"opt,omitempty"`
	}

	vin := dyn.V(map[string]dyn.Value{"opt": dyn.V("value")})

	vout, diags := Normalize(Tmp{}, vin, DropEmptyStrings)
	assert.Empty(t, diags)
	opt, ok := vout.MustMap().Get(dyn.V("opt"))
	assert.True(t, ok)
	assert.Equal(t, "value", opt.MustString())
}

func TestNormalizeNestedDiagnosticPath(t *testing.T) {
	type Item struct {
		Foo int `json:"foo"`
	}
	type Tmp struct {
		Items []Item `json:"items"`
	}

	vin := dyn.V(map[string]dyn.Value{"items": dyn.V([]dyn.Value{
		dyn.V(map[string]dyn.Value{"foo": dyn.V(1)}),
		dyn.V(map[string]dyn.Value{"foo": dyn.V("bar")}),
	})})

	_, diags := Normalize(Tmp{}, vin)
	assert.Equal(t, diag.Diagnostics{{
		Severity:  diag.Warning,
		Summary:   `cannot parse "bar" as an integer`,
		Locations: []diag.Location{{}},
		Paths:     structpath.NewPathSlice("items", 1, "foo"),
	}}, diags)
}
