package root

import (
	"bytes"
	"encoding/json"
	"io"
	"reflect"
	"testing"
	"time"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/databricks-sdk-go/common/types/duration"
	"github.com/databricks/databricks-sdk-go/common/types/fieldmask"
	sdktime "github.com/databricks/databricks-sdk-go/common/types/time"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func skeletonValue(value any, requiredOnly bool) any {
	return jsonSkeleton(reflect.TypeOf(value), requiredOnly, map[reflect.Type]bool{})
}

// skeletonJSON builds the full skeleton for the type of v and marshals it,
// mirroring what --generate-skeleton prints. Comparing the JSON keeps the
// assertions close to the observed behavior and avoids fighting type-aware lints
// on any values.
func skeletonJSON(t *testing.T, value any) string {
	t.Helper()
	raw, err := json.Marshal(skeletonValue(value, false))
	require.NoError(t, err)
	return string(raw)
}

func TestJSONSkeletonPrimitives(t *testing.T) {
	assert.Equal(t, `""`, skeletonJSON(t, ""))
	assert.Equal(t, `false`, skeletonJSON(t, false))
	assert.Equal(t, `0`, skeletonJSON(t, int64(0)))
	assert.Equal(t, `0`, skeletonJSON(t, float64(0)))
}

func TestJSONSkeletonPointerIsDereferenced(t *testing.T) {
	var pointer *string
	assert.Equal(t, `""`, skeletonJSON(t, pointer))
}

func TestJSONSkeletonSliceShowsOneElement(t *testing.T) {
	assert.Equal(t, `[""]`, skeletonJSON(t, []string(nil)))
}

func TestJSONSkeletonMapIsEmptyObject(t *testing.T) {
	// Maps have no fixed keys, so the shape is an empty object.
	assert.Equal(t, `{}`, skeletonJSON(t, map[string]string(nil)))
}

func TestJSONSkeletonScalarWrapperTypesAreEmptyString(t *testing.T) {
	// The SDK marshals these to a single JSON string, not an object. Reflecting
	// into their (unexported) fields would render them as {}, so the skeleton must
	// special-case them to "".
	cases := []struct {
		name string
		val  any
	}{
		{
			name: "stdlib time.Time",
			val:  time.Time{},
		},
		{
			name: "sdk time.Time",
			val:  sdktime.Time{},
		},
		{
			name: "sdk duration.Duration",
			val:  duration.Duration{},
		},
		{
			name: "sdk fieldmask.FieldMask",
			val:  fieldmask.FieldMask{},
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			assert.Equal(t, `""`, skeletonJSON(t, testCase.val))
		})
	}
}

func TestJSONSkeletonStructUsesJSONTags(t *testing.T) {
	type inner struct {
		Value string `json:"value"`
	}
	type req struct {
		Renamed  string   `json:"renamed"`
		Untagged string   // no json tag: keeps the Go field name
		OmitTag  string   `json:"omit_tag,omitempty"`
		Nested   inner    `json:"nested"`
		Items    []inner  `json:"items"`
		Skipped  string   `json:"-"`
		unexp    string   //nolint:unused // exercises the unexported-field skip
		Force    []string `json:"-"`
	}

	want := map[string]any{
		"renamed":  "",
		"Untagged": "",
		"omit_tag": "",
		"nested":   map[string]any{"value": ""},
		"items":    []any{map[string]any{"value": ""}},
	}
	assert.Equal(t, want, skeletonValue(req{}, false))
}

func TestJSONSkeletonRequiredOnlyDropsOmitempty(t *testing.T) {
	type inner struct {
		Req string `json:"req"`
		Opt string `json:"opt,omitempty"`
	}
	type req struct {
		Required string `json:"required"`
		Optional string `json:"optional,omitempty"`
		OmitZero string `json:"omit_zero,omitzero"`
		// A required nested object keeps only its own required fields.
		Nested inner `json:"nested"`
		// An optional nested object is dropped entirely.
		OptNested inner `json:"opt_nested,omitempty"`
	}

	want := map[string]any{
		"required": "",
		"nested":   map[string]any{"req": ""},
	}
	assert.Equal(t, want, skeletonValue(req{}, true))
}

func TestJSONSkeletonRequiredOnlyRecursesThroughSlices(t *testing.T) {
	type elem struct {
		Key string `json:"key"`
		Val string `json:"val,omitempty"`
	}
	type req struct {
		Items []elem `json:"items"`
	}

	want := map[string]any{"items": []any{map[string]any{"key": ""}}}
	assert.Equal(t, want, skeletonValue(req{}, true))
}

func TestJSONSkeletonBytesAndArrays(t *testing.T) {
	assert.Equal(t, `""`, skeletonJSON(t, []byte(nil)))
	assert.Equal(t, `[0]`, skeletonJSON(t, [1]byte{}))
	assert.Equal(t, `[""]`, skeletonJSON(t, [1]string{}))
}

func TestJSONSkeletonExpandsSiblingTypes(t *testing.T) {
	type child struct {
		Name string `json:"name"`
	}
	type body struct {
		First  *child `json:"first"`
		Second child  `json:"second"`
		Any    any    `json:"any"`
	}
	assert.JSONEq(t, `{"first":{"name":""},"second":{"name":""},"any":null}`, skeletonJSON(t, body{}))
}

func TestJSONSkeletonRecursiveTypeTerminates(t *testing.T) {
	// A self-referential type would recurse forever without the seen guard; the
	// back-edge collapses to an empty object.
	type node struct {
		Name  string  `json:"name"`
		Child *node   `json:"child"`
		Kids  []*node `json:"kids"`
	}

	want := map[string]any{
		"name":  "",
		"child": map[string]any{},
		"kids":  []any{map[string]any{}},
	}
	assert.Equal(t, want, skeletonValue(node{}, false))
}

// requestBody is a stand-in request struct for the flag-wiring tests.
type requestBody struct {
	Name  string `json:"name"`
	Extra string `json:"extra,omitempty"`
}

func newSkeletonTestCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:  "create NAME",
		Args: cobra.ExactArgs(1),
		// Mimic a generated command: --json unmarshals into the request, and the
		// real work needs a workspace client.
		PreRunE: func(cmd *cobra.Command, args []string) error {
			return assert.AnError
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			return assert.AnError
		},
	}
	cmd.Flags().String("json", "", "request body")
	RegisterGenerateSkeleton[requestBody](cmd)
	return cmd
}

func runSkeletonCmd(t *testing.T, args ...string) (string, error) {
	t.Helper()
	cmd := newSkeletonTestCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetContext(cmdio.InContext(t.Context(), cmdio.NewTestIOWith(nil, &out, &out, cmdio.TestOptions{})))
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), err
}

func TestRegisterGenerateSkeletonPreservesNormalPath(t *testing.T) {
	// Without a skeleton flag, the original PreRunE runs (returns before the API
	// call).
	_, err := runSkeletonCmd(t, "some-name")
	assert.ErrorIs(t, err, assert.AnError)
}

func TestRegisterGenerateSkeletonPreservesRunAndArguments(t *testing.T) {
	var received []string
	var preRan bool
	cmd := &cobra.Command{
		Use:  "create NAME",
		Args: cobra.ExactArgs(1),
		PreRunE: func(*cobra.Command, []string) error {
			preRan = true
			return nil
		},
		RunE: func(_ *cobra.Command, args []string) error {
			received = args
			return assert.AnError
		},
	}
	RegisterGenerateSkeleton[requestBody](cmd)
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	cmd.SetArgs([]string{"name"})
	assert.ErrorIs(t, cmd.Execute(), assert.AnError)
	assert.True(t, preRan)
	assert.Equal(t, []string{"name"}, received)
}

type skeletonErrorWriter struct{}

func (skeletonErrorWriter) Write([]byte) (int, error) {
	return 0, assert.AnError
}

func TestRegisterGenerateSkeletonWriteError(t *testing.T) {
	cmd := newSkeletonTestCmd()
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	cmd.SetContext(cmdio.InContext(t.Context(), cmdio.NewTestIOWith(nil, skeletonErrorWriter{}, io.Discard, cmdio.TestOptions{})))
	cmd.SetArgs([]string{"--generate-skeleton"})
	assert.ErrorIs(t, cmd.Execute(), assert.AnError)
}
