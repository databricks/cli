package root

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"testing"
	"time"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/databricks-sdk-go/common/types/duration"
	"github.com/databricks/databricks-sdk-go/common/types/fieldmask"
	sdktime "github.com/databricks/databricks-sdk-go/common/types/time"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func skeletonJSON(t *testing.T, value any, requiredOnly bool) string {
	t.Helper()
	return skeletonJSONWithout(t, value, requiredOnly, nil)
}

func skeletonJSONWithout(t *testing.T, value any, requiredOnly bool, outputOnly map[string][]string) string {
	t.Helper()
	skeleton, err := jsonSkeleton(reflect.TypeOf(value), requiredOnly, outputOnly)
	require.NoError(t, err)
	raw, err := json.Marshal(skeleton)
	require.NoError(t, err)
	return string(raw)
}

func TestJSONSkeletonPrimitives(t *testing.T) {
	assert.Equal(t, `""`, skeletonJSON(t, "", false))
	assert.Equal(t, `false`, skeletonJSON(t, false, false))
	assert.Equal(t, `0`, skeletonJSON(t, int64(0), false))
	assert.Equal(t, `0`, skeletonJSON(t, float64(0), false))
}

func TestJSONSkeletonPointerIsDereferenced(t *testing.T) {
	var pointer *string
	assert.Equal(t, `""`, skeletonJSON(t, pointer, false))
}

func TestJSONSkeletonSliceShowsOneElement(t *testing.T) {
	assert.Equal(t, `[""]`, skeletonJSON(t, []string(nil), false))
}

func TestJSONSkeletonMapIsEmptyObject(t *testing.T) {
	// Maps have no fixed keys, so the shape is an empty object.
	assert.Equal(t, `{}`, skeletonJSON(t, map[string]string(nil), false))
}

func TestJSONSkeletonScalarWrapperTypesAreEmptyString(t *testing.T) {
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
		{
			name: "sdk timestamp pointer",
			val:  (*sdktime.Time)(nil),
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			assert.Equal(t, `""`, skeletonJSON(t, testCase.val, false))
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

	assert.JSONEq(t, `{"renamed":"","Untagged":"","omit_tag":"","nested":{"value":""},"items":[{"value":""}]}`, skeletonJSON(t, req{}, false))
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

	assert.JSONEq(t, `{"required":"","nested":{"req":""}}`, skeletonJSON(t, req{}, true))
}

func TestJSONSkeletonRequiredOnlyRecursesThroughSlices(t *testing.T) {
	type elem struct {
		Key string `json:"key"`
		Val string `json:"val,omitempty"`
	}
	type req struct {
		Items []elem `json:"items"`
	}

	assert.JSONEq(t, `{"items":[{"key":""}]}`, skeletonJSON(t, req{}, true))
}

func TestJSONSkeletonBytesAndArrays(t *testing.T) {
	assert.Equal(t, `""`, skeletonJSON(t, []byte(nil), false))
	assert.Equal(t, `[0]`, skeletonJSON(t, [1]byte{}, false))
	assert.Equal(t, `[""]`, skeletonJSON(t, [1]string{}, false))
}

func TestJSONSkeletonRawMessageIsNull(t *testing.T) {
	type body struct {
		Labels json.RawMessage `json:"labels"`
	}
	assert.JSONEq(t, `{"labels":null}`, skeletonJSON(t, body{}, true))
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
	assert.JSONEq(t, `{"first":{"name":""},"second":{"name":""},"any":null}`, skeletonJSON(t, body{}, false))
}

func TestJSONSkeletonRecursiveTypeTerminates(t *testing.T) {
	type node struct {
		Name  string  `json:"name"`
		Child *node   `json:"child"`
		Kids  []*node `json:"kids"`
	}

	want := `{"name":"","child":{"name":"","child":{},"kids":[{}]},"kids":[{"name":"","child":{},"kids":[{}]}]}`
	assert.JSONEq(t, want, skeletonJSON(t, node{}, false))
}

func TestJSONSkeletonRecursiveSliceTerminates(t *testing.T) {
	type recursive []recursive
	assert.JSONEq(t, `[[[]]]`, skeletonJSON(t, recursive{}, false))
}

func TestJSONSkeletonEmbeddedFields(t *testing.T) {
	type Fields struct {
		Required string `json:"required"`
		Optional string `json:"optional,omitempty"`
	}
	type PointerFields struct {
		Pointer string `json:"pointer"`
	}
	type TaggedFields struct {
		Tagged string `json:"tagged"`
	}
	type Label string
	type body struct {
		Before string `json:"before"`
		Fields `json:",omitempty"`
		*PointerFields
		TaggedFields `json:"named,omitempty"`
		Label
		After string `json:"after"`
	}
	assert.JSONEq(t, `{"before":"","required":"","optional":"","pointer":"","named":{"tagged":""},"Label":"","after":""}`, skeletonJSON(t, body{}, false))
	assert.JSONEq(t, `{"before":"","required":"","pointer":"","Label":"","after":""}`, skeletonJSON(t, body{}, true))
}

type OutputOnlyStatus struct {
	State   string `json:"state"`
	Message string `json:"message,omitempty"`
}

type OutputOnlyAudit struct {
	CreatedBy string `json:"created_by,omitempty"`
	Comment   string `json:"comment,omitempty"`
}

type OutputOnlyBody struct {
	Name     string             `json:"name"`
	ID       string             `json:"id"`
	Status   OutputOnlyStatus   `json:"status"`
	Statuses []OutputOnlyStatus `json:"statuses"`
	OutputOnlyAudit
}

func TestJSONSkeletonDropsOutputOnlyFields(t *testing.T) {
	outputOnly := map[string][]string{
		"root.OutputOnlyBody":   {"id"},
		"root.OutputOnlyStatus": {"state"},
		"root.OutputOnlyAudit":  {"created_by"},
	}

	assert.JSONEq(t, `{"name":"","status":{"message":""},"statuses":[{"message":""}],"comment":""}`,
		skeletonJSONWithout(t, OutputOnlyBody{}, false, outputOnly))
	assert.JSONEq(t, `{"name":"","status":{},"statuses":[{}]}`,
		skeletonJSONWithout(t, OutputOnlyBody{}, true, outputOnly))
}

func TestJSONSkeletonDropsOutputOnlySDKFields(t *testing.T) {
	// The generated table is keyed by the SDK's package and type name.
	skeleton := skeletonJSONWithout(t, catalog.EntityTagAssignment{}, false, skeletonOutputOnlyFields)
	assert.Contains(t, skeleton, `"tag_key"`)
	assert.NotContains(t, skeleton, `"update_time"`)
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
	originalRun := cmd.RunE
	RegisterGenerateSkeleton[requestBody](cmd)
	require.Equal(t, reflect.ValueOf(originalRun).Pointer(), reflect.ValueOf(cmd.RunE).Pointer())
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	cmd.SetArgs([]string{"name"})
	assert.ErrorIs(t, cmd.Execute(), assert.AnError)
	assert.True(t, preRan)
	assert.Equal(t, []string{"name"}, received)
}

var errSkeletonWrite = errors.New("skeleton write failed")

type skeletonErrorWriter struct{}

func (skeletonErrorWriter) Write([]byte) (int, error) {
	return 0, errSkeletonWrite
}

func TestRegisterGenerateSkeletonWriteError(t *testing.T) {
	cmd := newSkeletonTestCmd()
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	cmd.SetContext(cmdio.InContext(t.Context(), cmdio.NewTestIOWith(nil, skeletonErrorWriter{}, io.Discard, cmdio.TestOptions{})))
	cmd.SetArgs([]string{"--generate-skeleton"})
	err := cmd.Execute()
	assert.ErrorIs(t, err, errSkeletonWrite)
	assert.NotErrorIs(t, err, assert.AnError)
}

func TestRegisterGenerateSkeletonPrintsBodyAndRestoresRun(t *testing.T) {
	cmd := newSkeletonTestCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetContext(cmdio.InContext(t.Context(), cmdio.NewTestIOWith(nil, &out, &out, cmdio.TestOptions{})))
	originalRun := reflect.ValueOf(cmd.RunE).Pointer()
	cmd.SetArgs([]string{"--generate-skeleton=required"})
	require.NoError(t, cmd.Execute())
	assert.JSONEq(t, `{"name":""}`, out.String())
	assert.Equal(t, originalRun, reflect.ValueOf(cmd.RunE).Pointer())
}
