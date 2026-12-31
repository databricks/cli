package structvar_test

import (
	"reflect"
	"testing"

	"github.com/databricks/cli/libs/structs/structvar"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type TestObj struct {
	Name string            `json:"name"`
	Age  int               `json:"age"`
	Tags map[string]string `json:"tags"`
}

// newTestStructVar creates a fresh StructVar instance for testing
func newTestStructVar(t *testing.T) *structvar.StructVar {
	return structvar.NewStructVar(
		&TestObj{
			Name: "OldName",
			Age:  25,
			Tags: map[string]string{
				"env": "old_env",
			},
		},
		map[string]string{
			"name":            "${var.name}",
			"age":             "${var.age}",
			"tags['version']": "${var.version}",
		},
	)
}

func TestResolveRef(t *testing.T) {
	tests := []struct {
		name         string
		setup        func() *structvar.StructVar // custom setup for special cases
		reference    string
		value        any
		expectedObj  *TestObj
		expectedRefs map[string]string
		errorMsg     string // if set, test expects an error containing this message
	}{
		{
			name:      "resolve simple field reference",
			reference: "${var.name}",
			value:     "NewName",
			expectedObj: &TestObj{
				Name: "NewName",
				Age:  25,
				Tags: map[string]string{
					"env": "old_env",
				},
			},
			expectedRefs: map[string]string{
				"age":             "${var.age}",
				"tags['version']": "${var.version}",
			},
		},
		{
			name:      "resolve age field reference",
			reference: "${var.age}",
			value:     99,
			expectedObj: &TestObj{
				Name: "OldName",
				Age:  99,
				Tags: map[string]string{
					"env": "old_env",
				},
			},
			expectedRefs: map[string]string{
				"name":            "${var.name}",
				"tags['version']": "${var.version}",
			},
		},
		{
			name:      "resolve map field reference",
			reference: "${var.version}",
			value:     "new_version",
			expectedObj: &TestObj{
				Name: "OldName",
				Age:  25,
				Tags: map[string]string{
					"env":     "old_env",
					"version": "new_version",
				},
			},
			expectedRefs: map[string]string{
				"name": "${var.name}",
				"age":  "${var.age}",
			},
		},
		{
			name:      "reference not found returns error",
			reference: "${var.nonexistent}",
			value:     "NewName",
			errorMsg:  "reference not found",
		},
		{
			name: "error on invalid path",
			setup: func() *structvar.StructVar {
				return structvar.NewStructVar(
					&TestObj{},
					map[string]string{
						"invalid[path": "${var.test}",
					},
				)
			},
			reference: "${var.test}",
			value:     "value",
			errorMsg:  "invalid path",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Create instance for this test
			var sv *structvar.StructVar
			if tt.setup != nil {
				sv = tt.setup()
			} else {
				sv = newTestStructVar(t)
			}

			err := sv.ResolveRef(tt.reference, tt.value)

			if tt.errorMsg != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.errorMsg)
				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.expectedObj, sv.Value)
			assert.Equal(t, tt.expectedRefs, sv.Refs)
		})
	}
}

func TestResolveRefMultiReference(t *testing.T) {
	sv := structvar.NewStructVar(
		&TestObj{
			Name: "OldName",
		},
		map[string]string{
			"name": "${var.prefix} ${var.suffix}",
		},
	)

	// Resolve one reference
	err := sv.ResolveRef("${var.prefix}", "Hello")
	require.NoError(t, err)

	// The value should be partially resolved
	assert.Equal(t, "Hello ${var.suffix}", sv.Value.(*TestObj).Name)
	assert.Equal(t, map[string]string{
		"name": "Hello ${var.suffix}", // partially resolved
	}, sv.Refs)

	// Resolve the remaining reference
	err = sv.ResolveRef("${var.suffix}", "World")
	require.NoError(t, err)

	// Now it should be fully resolved
	assert.Equal(t, "Hello World", sv.Value.(*TestObj).Name)
	assert.Equal(t, map[string]string{}, sv.Refs) // fully resolved, reference removed
}

// A value that does not fit its field may hold a secret, so the errors of both reference
// resolutions must name the value's type without printing the value itself.
func TestResolveRefErrorLeavesOutValue(t *testing.T) {
	secret := &TestObj{Name: "s3cr3t"}

	// A pure reference set to a value of the wrong type fails the set.
	sv := structvar.NewStructVar(
		&TestObj{},
		map[string]string{"age": "${var.name}"},
	)
	err := sv.ResolveRef("${var.name}", secret)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "*structvar_test.TestObj")
	assert.NotContains(t, err.Error(), "s3cr3t")

	// A partial reference whose value has no string form fails the conversion.
	sv = structvar.NewStructVar(
		&TestObj{},
		map[string]string{"name": "x ${var.name}"},
	)
	err = sv.ResolveRef("${var.name}", secret)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "*structvar_test.TestObj")
	assert.NotContains(t, err.Error(), "s3cr3t")

	// A string that does not parse into the field's type fails the set; the quoted
	// input of the parse error is the value and must stay out of the message too.
	sv = structvar.NewStructVar(
		&TestObj{},
		map[string]string{"age": "${var.name}"},
	)
	err = sv.ResolveRef("${var.name}", "job bar")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "cannot parse value as int")
	assert.NotContains(t, err.Error(), "job bar")
}

func TestResolveRefEscaped(t *testing.T) {
	tests := []struct {
		name     string
		template string
		want     string
	}{
		{
			name:     "escaped placeholder beside a real reference",
			template: "$${runtime} ${var.name}",
			want:     "${runtime} Resolved",
		},
		{
			name:     "same name escaped first must not be substituted",
			template: "$${var.name} ${var.name}",
			want:     "${var.name} Resolved",
		},
		{
			name:     "same name real first",
			template: "${var.name} $${var.name}",
			want:     "Resolved ${var.name}",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sv := structvar.NewStructVar(
				&TestObj{Name: tt.template},
				map[string]string{"name": tt.template},
			)

			require.NoError(t, sv.ResolveRef("${var.name}", "Resolved"))

			// The struct holds the unescaped value that is sent to the API, and the
			// entry is dropped because the only reference left is a literal.
			assert.Equal(t, tt.want, sv.Value.(*TestObj).Name)
			assert.Empty(t, sv.Refs)
		})
	}
}

func TestResolveRefValueHoldsLiteral(t *testing.T) {
	tests := []struct {
		name  string
		value string
		want  string
	}{
		{
			name:  "literal placeholder",
			value: "run with ${param}",
			want:  "like a: run with ${param}",
		},
		{
			name:  "literal that names a resource field",
			value: "run with ${resources.jobs.a.name}",
			want:  "like a: run with ${resources.jobs.a.name}",
		},
		{
			name:  "literal with a doubled dollar",
			value: "run with $${param}",
			want:  "like a: run with $${param}",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sv := structvar.NewStructVar(
				&TestObj{},
				map[string]string{"name": "like a: ${var.name}"},
			)

			require.NoError(t, sv.ResolveRef("${var.name}", tt.value))

			// A resolved value is literal text: a "${...}" in it is not a reference
			// still to resolve, and reaches the struct as it is.
			assert.Equal(t, tt.want, sv.Value.(*TestObj).Name)
			assert.Empty(t, sv.Refs)
		})
	}
}

func TestResolveRefValueHoldsPendingReference(t *testing.T) {
	sv := structvar.NewStructVar(
		&TestObj{},
		map[string]string{"name": "${var.name} ${var.other}"},
	)

	// The value spells the other reference of the same field.
	require.NoError(t, sv.ResolveRef("${var.name}", "${var.other}"))
	assert.Equal(t, "${var.other} ${var.other}", sv.Value.(*TestObj).Name)
	assert.Equal(t, map[string]string{"name": "$${var.other} ${var.other}"}, sv.Refs)

	// Only the real reference is substituted, not the one that came in with the value.
	require.NoError(t, sv.ResolveRef("${var.other}", "X"))
	assert.Equal(t, "${var.other} X", sv.Value.(*TestObj).Name)
	assert.Empty(t, sv.Refs)
}

func TestResolveRefJSONField(t *testing.T) {
	// A quote, a backslash, a line break and a character json.Marshal escapes for HTML.
	value := "say \"hi\"\\\n<"
	raw := value
	escaped := `say \"hi\"\\\n\u003c`

	tests := []struct {
		name string
		ref  string
		want string
	}{
		{
			name: "inside a string",
			ref:  `{"a":"x ${var.name} y"}`,
			want: `{"a":"x ` + escaped + ` y"}`,
		},
		{
			name: "after an escaped quote",
			ref:  `{"a":"\" ${var.name}"}`,
			want: `{"a":"\" ` + escaped + `"}`,
		},
		{
			name: "after an escaped backslash",
			ref:  `{"a":"\\","b":${var.name}}`,
			want: `{"a":"\\","b":` + raw + `}`,
		},
		{
			name: "in a key and outside a string",
			ref:  `{"${var.name}":${var.name}}`,
			want: `{"` + escaped + `":` + raw + `}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sv := structvar.NewStructVar(&TestObj{}, map[string]string{"name": tt.ref})
			require.NoError(t, sv.ResolveRef("${var.name}", value, "name"))
			assert.Equal(t, tt.want, sv.Value.(*TestObj).Name)
			assert.Empty(t, sv.Refs)
		})
	}
}

func TestResolveRefNotJSONField(t *testing.T) {
	sv := structvar.NewStructVar(&TestObj{}, map[string]string{"name": `{"a":"${var.name}"}`})
	require.NoError(t, sv.ResolveRef("${var.name}", `say "hi"`, "tags"))
	assert.Equal(t, `{"a":"say "hi""}`, sv.Value.(*TestObj).Name)
}

func TestResolveRefJSONFieldKeepsLiteralReference(t *testing.T) {
	sv := structvar.NewStructVar(&TestObj{}, map[string]string{"name": `{"a":"${var.name} ${var.other}"}`})

	// The value spells the other reference of the same field, inside quotes.
	require.NoError(t, sv.ResolveRef("${var.name}", `"${var.other}"`, "name"))
	assert.Equal(t, `{"a":"\"${var.other}\" ${var.other}"}`, sv.Value.(*TestObj).Name)
	assert.Equal(t, map[string]string{"name": `{"a":"\"$${var.other}\" ${var.other}"}`}, sv.Refs)

	require.NoError(t, sv.ResolveRef("${var.other}", "X", "name"))
	assert.Equal(t, `{"a":"\"${var.other}\" X"}`, sv.Value.(*TestObj).Name)
	assert.Empty(t, sv.Refs)
}

func TestResolveRefJobSettings(t *testing.T) {
	// Create a realistic JobSettings based on the provided YAML config
	jobSettings := jobs.JobSettings{
		Name: "job foo",
		Tasks: []jobs.Task{
			{
				TaskKey: "job_task",
				RunJobTask: &jobs.RunJobTask{
					JobId: 0, // This will be resolved from the reference
				},
			},
		},
	}

	sv := structvar.NewStructVar(
		&jobSettings,
		map[string]string{
			"tasks[0].run_job_task.job_id": "${resources.jobs.bar.id}",
		},
	)

	// Resolve the reference with a realistic job ID value (as string that gets converted to int64)
	err := sv.ResolveRef("${resources.jobs.bar.id}", "123")
	require.NoError(t, err)

	// Verify the job ID was set correctly
	updatedSettings := sv.Value.(*jobs.JobSettings)
	assert.Equal(t, "job foo", updatedSettings.Name)
	assert.Len(t, updatedSettings.Tasks, 1)
	assert.Equal(t, "job_task", updatedSettings.Tasks[0].TaskKey)
	assert.NotNil(t, updatedSettings.Tasks[0].RunJobTask)
	assert.Equal(t, int64(123), updatedSettings.Tasks[0].RunJobTask.JobId)

	// Verify the reference was removed after resolution
	assert.Empty(t, sv.Refs)
}

func TestToJSONAndBack(t *testing.T) {
	original := structvar.NewStructVar(
		&TestObj{
			Name: "TestName",
			Age:  30,
			Tags: map[string]string{
				"env": "prod",
			},
		},
		map[string]string{
			"name": "${var.name}",
		},
	)

	// Convert to JSON
	svJSON, err := original.ToJSON()
	require.NoError(t, err)
	assert.NotEmpty(t, svJSON.Value)
	assert.Equal(t, original.Refs, svJSON.Refs)

	// Convert back to StructVar
	restored, err := svJSON.ToStructVar(reflect.TypeFor[*TestObj]())
	require.NoError(t, err)

	// Verify the restored value matches
	assert.Equal(t, original.Value, restored.Value)
	assert.Equal(t, original.Refs, restored.Refs)
}

func TestToStructVarRequiresPointerType(t *testing.T) {
	svJSON := &structvar.StructVarJSON{
		Value: []byte(`{"name":"test"}`),
	}

	// Should fail with non-pointer type
	_, err := svJSON.ToStructVar(reflect.TypeFor[TestObj]())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "expecting pointer")

	// Should succeed with pointer type
	sv, err := svJSON.ToStructVar(reflect.TypeFor[*TestObj]())
	require.NoError(t, err)
	assert.Equal(t, "test", sv.Value.(*TestObj).Name)
}

func TestResolveRefLossyNumericConversion(t *testing.T) {
	sv := structvar.NewStructVar(&TestObj{Age: 25}, map[string]string{"age": "${var.age}"})

	err := sv.ResolveRef("${var.age}", 1.9)
	require.ErrorContains(t, err, "value 1.9 is not an integer")
	assert.Equal(t, 25, sv.Value.(*TestObj).Age)
	assert.Contains(t, sv.Refs, "age")
}
