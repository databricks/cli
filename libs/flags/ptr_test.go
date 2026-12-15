package flags

import (
	"testing"

	"github.com/spf13/pflag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// valueFlags defines, on classic, the flag of pflag that sets a value field of type T,
// and returns that field.
func valueFlag[T PtrValue](classic *pflag.FlagSet, name, usage string) *T {
	var value T
	switch p := any(&value).(type) {
	case *string:
		classic.StringVar(p, name, *p, usage)
	case *bool:
		classic.BoolVar(p, name, *p, usage)
	case *int:
		classic.IntVar(p, name, *p, usage)
	case *int64:
		classic.Int64Var(p, name, *p, usage)
	case *float64:
		classic.Float64Var(p, name, *p, usage)
	}
	return &value
}

type ptrCase struct {
	name string
	args []string
	// want is the value that the pointer field holds, nil for a zero value.
	want any
	// wantErr is set when the classic flag fails too, with the same error.
	wantErr bool
}

// testPtr checks that PtrVar's flag has the help of pflag's own flag of type T, and that
// it parses each case's args as that flag does.
func testPtr[T PtrValue](t *testing.T, cases []ptrCase) {
	t.Helper()
	classicUsage := pflag.NewFlagSet("classic", pflag.ContinueOnError)
	valueFlag[T](classicUsage, "field", "Usage of the field.")
	var unused *T
	modularUsage := pflag.NewFlagSet("modular", pflag.ContinueOnError)
	PtrVar(modularUsage, &unused, "field", "Usage of the field.")
	assert.Equal(t, classicUsage.FlagUsages(), modularUsage.FlagUsages())
	// The help leaves out a bool flag's type, so the type is compared too.
	classicType := classicUsage.Lookup("field").Value.Type()
	assert.Equal(t, classicType, modularUsage.Lookup("field").Value.Type())

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			classic := pflag.NewFlagSet("classic", pflag.ContinueOnError)
			value := valueFlag[T](classic, "field", "")
			classicErr := classic.Parse(tc.args)

			var field *T
			modular := pflag.NewFlagSet("modular", pflag.ContinueOnError)
			PtrVar(modular, &field, "field", "")
			modularErr := modular.Parse(tc.args)

			if tc.wantErr {
				require.Error(t, classicErr)
				assert.EqualError(t, modularErr, classicErr.Error())
				return
			}
			require.NoError(t, classicErr)
			require.NoError(t, modularErr)
			classicString := classic.Lookup("field").Value.String()
			assert.Equal(t, classicString, modular.Lookup("field").Value.String())
			if tc.want == nil {
				var zero T
				assert.Equal(t, zero, *value)
				assert.Nil(t, field)
				return
			}
			assert.Equal(t, tc.want, *value)
			require.NotNil(t, field)
			assert.Equal(t, tc.want, *field)
		})
	}
}

func TestPtrString(t *testing.T) {
	testPtr[string](t, []ptrCase{
		{
			name: "value",
			args: []string{"--field", "a"},
			want: "a",
		},
		{
			name: "empty value",
			args: []string{"--field", ""},
		},
		{
			name: "unset",
		},
	})
}

func TestPtrBool(t *testing.T) {
	testPtr[bool](t, []ptrCase{
		{
			name: "no value",
			args: []string{"--field"},
			want: true,
		},
		{
			name: "true",
			args: []string{"--field=true"},
			want: true,
		},
		{
			name: "false",
			args: []string{"--field=false"},
		},
		{
			name:    "invalid",
			args:    []string{"--field=yes"},
			wantErr: true,
		},
	})
}

func TestPtrInt(t *testing.T) {
	testPtr[int](t, []ptrCase{
		{
			name: "value",
			args: []string{"--field", "3"},
			want: 3,
		},
		{
			name: "hexadecimal",
			args: []string{"--field", "0x10"},
			want: 16,
		},
		{
			name: "zero",
			args: []string{"--field", "0"},
		},
		{
			name:    "invalid",
			args:    []string{"--field", "three"},
			wantErr: true,
		},
	})
}

func TestPtrInt64(t *testing.T) {
	testPtr[int64](t, []ptrCase{
		{
			name: "value above the int64 range",
			args: []string{"--field", "18000000000000000123"},
			// Above the int64 range, so both fail.
			wantErr: true,
		},
		{
			name: "value above 2^53",
			args: []string{"--field", "9007199254740993"},
			want: int64(9007199254740993),
		},
		{
			name: "zero",
			args: []string{"--field", "0"},
		},
		{
			name:    "invalid",
			args:    []string{"--field", "1.5"},
			wantErr: true,
		},
	})
}

func TestPtrFloat64(t *testing.T) {
	testPtr[float64](t, []ptrCase{
		{
			name: "value",
			args: []string{"--field", "1.5"},
			want: 1.5,
		},
		{
			name: "zero",
			args: []string{"--field", "0.0"},
		},
		{
			name:    "invalid",
			args:    []string{"--field", "one"},
			wantErr: true,
		},
	})
}

// TestIntPtr checks that IntPtrVar's flag has the help and the type of pflag's int flag,
// and that it parses each case's args as that flag does.
func TestIntPtr(t *testing.T) {
	classicUsage := pflag.NewFlagSet("classic", pflag.ContinueOnError)
	valueFlag[int](classicUsage, "field", "Usage of the field.")
	var unused *int64
	modularUsage := pflag.NewFlagSet("modular", pflag.ContinueOnError)
	IntPtrVar(modularUsage, &unused, "field", "Usage of the field.")
	assert.Equal(t, classicUsage.FlagUsages(), modularUsage.FlagUsages())
	assert.Equal(t, "int", modularUsage.Lookup("field").Value.Type())

	for _, tc := range []ptrCase{
		{
			name: "value",
			args: []string{"--field", "3"},
			want: int64(3),
		},
		{
			name: "value above the int32 range",
			args: []string{"--field", "3000000000"},
			want: int64(3000000000),
		},
		{
			name: "hexadecimal",
			args: []string{"--field", "0x10"},
			want: int64(16),
		},
		{
			name: "zero",
			args: []string{"--field", "0"},
		},
		{
			name:    "invalid",
			args:    []string{"--field", "three"},
			wantErr: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			classic := pflag.NewFlagSet("classic", pflag.ContinueOnError)
			value := valueFlag[int](classic, "field", "")
			classicErr := classic.Parse(tc.args)

			var field *int64
			modular := pflag.NewFlagSet("modular", pflag.ContinueOnError)
			IntPtrVar(modular, &field, "field", "")
			modularErr := modular.Parse(tc.args)

			if tc.wantErr {
				require.Error(t, classicErr)
				assert.EqualError(t, modularErr, classicErr.Error())
				return
			}
			require.NoError(t, classicErr)
			require.NoError(t, modularErr)
			classicString := classic.Lookup("field").Value.String()
			assert.Equal(t, classicString, modular.Lookup("field").Value.String())
			if tc.want == nil {
				assert.Equal(t, 0, *value)
				assert.Nil(t, field)
				return
			}
			assert.Equal(t, tc.want, int64(*value))
			require.NotNil(t, field)
			assert.Equal(t, tc.want, *field)
		})
	}
}

func TestPtrKeepsTheFieldForTheDefault(t *testing.T) {
	value := "preset"
	field := &value
	fs := pflag.NewFlagSet("modular", pflag.ContinueOnError)
	PtrVar(fs, &field, "field", "")
	assert.Equal(t, "preset", fs.Lookup("field").DefValue)
	require.NoError(t, fs.Parse(nil))
	assert.Equal(t, "preset", *field)
}

func TestPtrStringReadsANilField(t *testing.T) {
	var field *int
	fs := pflag.NewFlagSet("modular", pflag.ContinueOnError)
	PtrVar(fs, &field, "field", "")
	require.NoError(t, fs.Parse([]string{"--field", "5"}))
	require.NotNil(t, field)
	// Set leaves 5 in the bound value, so String must not show it once the field is nil.
	field = nil
	assert.Equal(t, "0", fs.Lookup("field").Value.String())
}
