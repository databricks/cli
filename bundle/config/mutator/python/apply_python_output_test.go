package python

import (
	"encoding/json"
	"math"
	"testing"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/mutator/resourcemutator"

	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structvar"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type applyPythonOutputTestCase struct {
	name string

	input  any
	output any

	added   []resourcemutator.ResourceKey
	updated []resourcemutator.ResourceKey
	deleted []resourcemutator.ResourceKey
}

func TestApplyPythonOutput(t *testing.T) {
	job1 := mapOf("name", "job 1")
	job2 := mapOf("name", "job 2")

	testCases := []applyPythonOutputTestCase{
		{
			name:   "add job (0)",
			input:  emptyMap(),
			output: mapOf("resources", mapOf("jobs", mapOf("job_1", job1))),
			added: []resourcemutator.ResourceKey{
				{
					Type: "jobs",
					Name: "job_1",
				},
			},
		},
		{
			name:   "add job (1)",
			input:  mapOf("resources", emptyMap()),
			output: mapOf("resources", mapOf("jobs", mapOf("job_1", job1))),
			added: []resourcemutator.ResourceKey{
				{
					Type: "jobs",
					Name: "job_1",
				},
			},
		},
		{
			name:   "add job (2)",
			input:  mapOf("resources", mapOf("jobs", emptyMap())),
			output: mapOf("resources", mapOf("jobs", mapOf("job_1", job1))),
			added: []resourcemutator.ResourceKey{
				{
					Type: "jobs",
					Name: "job_1",
				},
			},
		},
		{
			name:   "add job (3)",
			input:  mapOf("resources", mapOf("jobs", mapOf("job_1", job1))),
			output: mapOf("resources", mapOf("jobs", mapOf2("job_1", job1, "job_2", job2))),
			added: []resourcemutator.ResourceKey{
				{
					Type: "jobs",
					Name: "job_2",
				},
			},
		},
		{
			name:   "delete job (0)",
			input:  mapOf("resources", mapOf("jobs", mapOf("job_1", job1))),
			output: emptyMap(),
			deleted: []resourcemutator.ResourceKey{
				{
					Type: "jobs",
					Name: "job_1",
				},
			},
		},
		{
			name:   "delete job (1)",
			input:  mapOf("resources", mapOf("jobs", mapOf("job_1", job1))),
			output: mapOf("resources", emptyMap()),
			deleted: []resourcemutator.ResourceKey{
				{
					Type: "jobs",
					Name: "job_1",
				},
			},
		},
		{
			name:   "delete job (2)",
			input:  mapOf("resources", mapOf("jobs", mapOf("job_1", job1))),
			output: mapOf("resources", mapOf("jobs", emptyMap())),
			deleted: []resourcemutator.ResourceKey{
				{
					Type: "jobs",
					Name: "job_1",
				},
			},
		},
		{
			name:   "update job",
			input:  mapOf("resources", mapOf("jobs", mapOf("job_1", job1))),
			output: mapOf("resources", mapOf("jobs", mapOf("job_1", job2))),
			updated: []resourcemutator.ResourceKey{
				{
					Type: "jobs",
					Name: "job_1",
				},
			},
		},
		{
			name:   "update job through 'name' delete",
			input:  mapOf("resources", mapOf("jobs", mapOf("job_1", job1))),
			output: mapOf("resources", mapOf("jobs", mapOf("job_1", emptyMap()))),
			updated: []resourcemutator.ResourceKey{
				{
					Type: "jobs",
					Name: "job_1",
				},
			},
		},
		{
			name: "update job through 'description' insert",
			input: mapOf("resources", mapOf("jobs",
				mapOf("job_1", mapOf("name", "name")),
			)),
			output: mapOf("resources", mapOf("jobs",
				mapOf("job_1", mapOf2("name", "name", "description", "description")),
			)),
			updated: []resourcemutator.ResourceKey{
				{
					Type: "jobs",
					Name: "job_1",
				},
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			input := loadRoot(t, tc.input)
			output := loadRoot(t, tc.output)
			plan, state, err := applyPythonOutput(input, output)
			require.NoError(t, err)

			require.NoError(t, input.Override(plan))
			assert.Equal(t, output.View().AsAny(), input.View().AsAny())

			assert.ElementsMatch(t, tc.added, state.AddedResources.ToArray())
			assert.ElementsMatch(t, tc.updated, state.UpdatedResources.ToArray())
			assert.ElementsMatch(t, tc.deleted, state.DeletedResources.ToArray())
		})
	}
}

func TestMergeOutput_disallowDelete(t *testing.T) {
	input := loadRoot(t, mapOf("bundle", mapOf("name", "value")))
	output := loadRoot(t, emptyMap())

	_, _, err := applyPythonOutput(input, output)

	assert.EqualError(t, err, `unexpected change at "bundle" (delete)`)
}

func TestMergeOutput_disallowInsert(t *testing.T) {
	output := loadRoot(t, mapOf("bundle", mapOf("name", "value")))
	input := loadRoot(t, emptyMap())

	_, _, err := applyPythonOutput(input, output)

	assert.EqualError(t, err, `unexpected change at "bundle" (insert)`)
}

func TestMergeOutput_disallowUpdate(t *testing.T) {
	output := loadRoot(t, mapOf("bundle", mapOf("name", "value")))
	input := loadRoot(t, mapOf("bundle", mapOf("name", "new value")))

	_, _, err := applyPythonOutput(input, output)

	assert.EqualError(t, err, `unexpected change at "bundle.name" (update)`)
}

// loadRoot returns the configuration for the configuration tree v.
func loadRoot(t *testing.T, v any) *config.Root {
	raw, err := json.Marshal(v)
	require.NoError(t, err)
	r, diags := config.LoadFromBytes("output.json", raw)
	require.NoError(t, diags.Error())
	return r
}

// loadYAML returns the configuration in the YAML document yml; unlike JSON, YAML
// writes a whole float such as 1.0 as a float.
func loadYAML(t *testing.T, yml string) *config.Root {
	r, diags := config.LoadFromBytes("databricks.yml", []byte(yml))
	require.NoError(t, diags.Error())
	return r
}

// variableDefault returns the configuration with the default of variable x set to the
// YAML value v.
func variableDefault(t *testing.T, v string) *config.Root {
	return loadYAML(t, "variables:\n  x:\n    default: "+v+"\n")
}

// assertKeepsDefault applies the Python output and checks that the default of x is as
// it was in input.
func assertKeepsDefault(t *testing.T, input, output *config.Root) {
	t.Helper()
	want := input.View().Lookup(structpath.MustParsePath("variables.x.default")).AsAny()
	plan, _, err := applyPythonOutput(input, output)
	require.NoError(t, err)
	require.NoError(t, input.Override(plan))
	assert.Equal(t, want, input.View().Lookup(structpath.MustParsePath("variables.x.default")).AsAny())
}

func TestMergeOutput_wholeFloatAsInt(t *testing.T) {
	assertKeepsDefault(t, variableDefault(t, "1.0"), variableDefault(t, "1"))
}

func TestMergeOutput_wholeFloatAsInt_negativeZero(t *testing.T) {
	input := variableDefault(t, "-0.0")
	require.True(t, math.Signbit(input.Variables["x"].Default.(float64)))
	assertKeepsDefault(t, input, variableDefault(t, "0"))
}

// A field of a resource is typed: 60.0 written for an integer field is the integer 60, so
// Python returning 60 changes nothing.
func TestMergeOutput_wholeFloatAsInt_inResource(t *testing.T) {
	job := "resources:\n  jobs:\n    job_1:\n      timeout_seconds: "
	input := loadYAML(t, job+"60.0\n")
	output := loadYAML(t, job+"60\n")

	plan, state, err := applyPythonOutput(input, output)

	require.NoError(t, err)
	require.NoError(t, input.Override(plan))
	assert.Equal(t, 60, input.Resources.Jobs["job_1"].TimeoutSeconds)
	assert.Empty(t, state.UpdatedResources.ToArray())
}

func TestMergeOutput_wholeFloatAsInt_shortestDecimalAbove2p53(t *testing.T) {
	// json.Marshal writes 1234567890123456789.0 (stored as 1234567890123456768) as 1234567890123456800.
	assertKeepsDefault(t, variableDefault(t, "1234567890123456789.0"), variableDefault(t, "1234567890123456800"))
}

func TestMergeOutput_wholeFloatAsInt_int64Bounds(t *testing.T) {
	// 2^63 is outside int64: float64(MaxInt64) rounds to it, but the ints differ.
	_, _, err := applyPythonOutput(variableDefault(t, "9223372036854775808.0"), variableDefault(t, "9223372036854775807"))
	assert.EqualError(t, err, `unexpected change at "variables.x.default" (update)`)

	// -2^63 is MinInt64 exactly.
	assertKeepsDefault(t, variableDefault(t, "-9223372036854775808.0"), variableDefault(t, "-9223372036854775808"))
}

func TestMergeOutput_wholeFloatAsInt_inSequence(t *testing.T) {
	assertKeepsDefault(t, variableDefault(t, "[1.0, 2.0]"), variableDefault(t, "[1, 2]"))
}

func TestMergeOutput_wholeFloatAsInt_otherFieldUpdated(t *testing.T) {
	job := func(timeout, retries string) string {
		return "resources:\n  jobs:\n    job_1:\n      timeout_seconds: " + timeout + "\n      max_concurrent_runs: " + retries + "\n"
	}
	input := loadYAML(t, job("60.0", "1"))
	output := loadYAML(t, job("60", "2"))

	plan, state, err := applyPythonOutput(input, output)

	require.NoError(t, err)
	require.NoError(t, input.Override(plan))
	assert.Equal(t, 60, input.Resources.Jobs["job_1"].TimeoutSeconds)
	assert.Equal(t, []resourcemutator.ResourceKey{{Type: "jobs", Name: "job_1"}}, state.UpdatedResources.ToArray())
}

func TestMergeOutput_disallowNearbyIntAbove2p53(t *testing.T) {
	// float64(9007199254740993) rounds to 9007199254740992, but Python did change the value.
	_, _, err := applyPythonOutput(variableDefault(t, "9007199254740992.0"), variableDefault(t, "9007199254740993"))
	assert.EqualError(t, err, `unexpected change at "variables.x.default" (update)`)
}

func TestMergeOutput_disallowFloatToDifferentInt(t *testing.T) {
	_, _, err := applyPythonOutput(variableDefault(t, "1.5"), variableDefault(t, "1"))
	assert.EqualError(t, err, `unexpected change at "variables.x.default" (update)`)
}

type overrideVisitorOmitemptyTestCase struct {
	name        string
	path        *structpath.PathNode
	left        any
	expectedErr error
}

func TestCreateOverrideVisitor_omitempty(t *testing.T) {
	// Python output can omit empty sequences/mappings in output, because we don't track them as optional,
	// there is no semantic difference between empty and missing, so we keep them as they were before
	// Python code deleted them.

	testCases := []overrideVisitorOmitemptyTestCase{
		{
			name:        "undo delete of empty variables",
			path:        structpath.MustParsePath("variables"),
			left:        &[]string{},
			expectedErr: structvar.ErrOverrideUndoDelete,
		},
		{
			name:        "undo delete of empty job clusters",
			path:        structpath.MustParsePath("resources.jobs.job0.job_clusters"),
			left:        &[]string{},
			expectedErr: structvar.ErrOverrideUndoDelete,
		},
		{
			name:        "allow delete of non-empty job clusters",
			path:        structpath.MustParsePath("resources.jobs.job0.job_clusters"),
			left:        &[]string{"abc"},
			expectedErr: nil,
		},
		{
			name:        "undo delete of empty tags",
			path:        structpath.MustParsePath("resources.jobs.job0.tags"),
			left:        &map[string]string{},
			expectedErr: structvar.ErrOverrideUndoDelete,
		},
		{
			name: "allow delete of non-empty tags",
			path: structpath.MustParsePath("resources.jobs.job0.tags"),
			left: &map[string]string{"dev": "true"},

			expectedErr: nil,
		},
		{
			name:        "undo delete of nil",
			path:        structpath.MustParsePath("resources.jobs.job0.tags"),
			left:        (*map[string]string)(nil),
			expectedErr: structvar.ErrOverrideUndoDelete,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			_, visitor := createOverrideVisitor(nil, nil)

			err := visitor.VisitDelete(tc.path, structvar.NewView(tc.left, nil, nil))

			assert.Equal(t, tc.expectedErr, err)
		})
	}
}

func mapOf(key string, value any) any {
	return map[string]any{
		key: value,
	}
}

func mapOf2(key1 string, value1 any, key2 string, value2 any) any {
	return map[string]any{
		key1: value1,
		key2: value2,
	}
}

func emptyMap() any {
	return map[string]any{}
}
