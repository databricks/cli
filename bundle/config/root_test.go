package config

import (
	"encoding/json"
	"math"
	"reflect"
	"testing"

	"github.com/databricks/cli/bundle/config/variable"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRootMarshalUnmarshal(t *testing.T) {
	// Marshal empty
	buf, err := json.Marshal(&Root{})
	require.NoError(t, err)

	// Unmarshal empty
	var root Root
	err = json.Unmarshal(buf, &root)
	require.NoError(t, err)

	// Compare
	assert.True(t, reflect.DeepEqual(Root{}, root))
}

func TestRootLoad(t *testing.T) {
	root, diags := Load("../tests/basic/databricks.yml")
	require.NoError(t, diags.Error())
	assert.Equal(t, "basic", root.Bundle.Name)
}

func TestLoadForEachTaskInputs(t *testing.T) {
	for _, tc := range []struct {
		name   string
		inputs string
		want   string
	}{
		{name: "YAML array", inputs: "[input_1, input_2]", want: `["input_1","input_2"]`},
		{name: "YAML object array", inputs: "[{name: input_1, enabled: true}]", want: `[{"enabled":true,"name":"input_1"}]`},
		{name: "empty YAML array", inputs: "[]", want: `[]`},
		{name: "YAML dates", inputs: "[2024-01-01, 2024-01-02]", want: `["2024-01-01","2024-01-02"]`},
		{name: "nested YAML timestamp", inputs: "[{when: 2024-01-01T01:02:03.123+02:00}]", want: `[{"when":"2024-01-01T01:02:03.123+02:00"}]`},
		{name: "quoted YAML elements", inputs: `["a\"b", "line\nbreak"]`, want: `["a\"b","line\nbreak"]`},
		{name: "escaped reference in YAML array", inputs: `["$${var.item}"]`, want: `["$${var.item}"]`},
		{name: "JSON string", inputs: `'[ "input_1", "input_2" ]'`, want: `[ "input_1", "input_2" ]`},
		{name: "variable reference string", inputs: `${var.items}`, want: `${var.items}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config := "bundle:\n  name: foreach\nresources:\n  jobs:\n    fan:\n      tasks:\n        - task_key: fan\n          for_each_task:\n            inputs: " + tc.inputs + "\n            task:\n              task_key: inner\n"
			root, diags := LoadFromBytes("databricks.yml", []byte(config))
			require.NoError(t, diags.Error())
			inputs := root.Resources.Jobs["fan"].Tasks[0].ForEachTask.Inputs
			require.Equal(t, tc.want, inputs)

			body, err := json.Marshal(root.Resources.Jobs["fan"].Tasks[0].ForEachTask)
			require.NoError(t, err)
			var apiTask struct {
				Inputs string `json:"inputs"`
			}
			require.NoError(t, json.Unmarshal(body, &apiTask))
			assert.Equal(t, tc.want, apiTask.Inputs)
		})
	}
}

func TestLoadForEachTaskInputsRejectsArrayReferences(t *testing.T) {
	for _, tc := range []struct {
		name   string
		inputs string
		prefix string
		suffix string
		target bool
	}{
		{
			name:   "root element",
			inputs: `["${var.item}_x", y]`,
			prefix: "resources.jobs.fan",
			suffix: "[0]",
		},
		{
			name:   "nested object value",
			inputs: `[{name: "${var.item}"}]`,
			prefix: "resources.jobs.fan",
			suffix: "[0].name",
		},
		{
			name:   "object key",
			inputs: `[{"${var.item}": value}]`,
			prefix: "resources.jobs.fan",
			suffix: "[0]['${var.item}']",
		},
		{
			name:   "target override",
			inputs: `["${var.item}"]`,
			prefix: "targets.dev.resources.jobs.fan",
			suffix: "[0]",
			target: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var config string
			if tc.target {
				config = "bundle:\n  name: foreach\nvariables:\n  item:\n    default: input_1\ntargets:\n  dev:\n    resources:\n      jobs:\n        fan:\n          tasks:\n            - task_key: fan\n              for_each_task:\n                inputs: " + tc.inputs + "\n                task:\n                  task_key: inner\n"
			} else {
				config = "bundle:\n  name: foreach\nvariables:\n  item:\n    default: input_1\nresources:\n  jobs:\n    fan:\n      tasks:\n        - task_key: fan\n          for_each_task:\n            inputs: " + tc.inputs + "\n            task:\n              task_key: inner\n"
			}
			root, diags := LoadFromBytes("databricks.yml", []byte(config))
			require.Nil(t, root)
			require.ErrorContains(t, diags.Error(), "variable reference ${var.item} in a YAML array")
			require.Len(t, diags, 1)
			require.Len(t, diags[0].Paths, 1)
			assert.Equal(t, tc.prefix+".tasks[0].for_each_task.inputs"+tc.suffix, diags[0].Paths[0].String())
			require.Len(t, diags[0].Locations, 1)
			assert.Equal(t, "databricks.yml", diags[0].Locations[0].File)
		})
	}
}

func TestLoadForEachTaskInputsReferenceLocation(t *testing.T) {
	config := `resources:
  jobs:
    fan:
      tasks:
        - task_key: fan
          for_each_task:
            inputs:
              - literal
              - name: ${var.item}
`
	root, diags := LoadFromBytes("databricks.yml", []byte(config))
	require.Nil(t, root)
	require.Len(t, diags, 1)
	assert.Equal(t, []diag.Location{{File: "databricks.yml", Line: 9, Column: 23}}, diags[0].Locations)
}

func TestLoadForEachTaskInputsInTarget(t *testing.T) {
	config := `bundle:
  name: foreach
resources:
  jobs:
    fan:
      tasks:
        - task_key: fan
          for_each_task:
            inputs: [root_1]
            task:
              task_key: inner
targets:
  dev:
    resources:
      jobs:
        fan:
          tasks:
            - task_key: fan
              for_each_task:
                inputs: [input_1, input_2]
                task:
                  task_key: inner
`
	root, diags := LoadFromBytes("databricks.yml", []byte(config))
	require.NoError(t, diags.Error())
	require.Equal(t, `["root_1"]`, root.Resources.Jobs["fan"].Tasks[0].ForEachTask.Inputs)
	require.Equal(t, `["input_1","input_2"]`, root.Targets["dev"].Resources.Jobs["fan"].Tasks[0].ForEachTask.Inputs)
	_, err := root.MergeTargetOverrides("dev", nil)
	require.NoError(t, err)
	require.Len(t, root.Resources.Jobs["fan"].Tasks, 2)
	assert.Equal(t, `["root_1"]`, root.Resources.Jobs["fan"].Tasks[0].ForEachTask.Inputs)
	assert.Equal(t, `["input_1","input_2"]`, root.Resources.Jobs["fan"].Tasks[1].ForEachTask.Inputs)
}

func TestLoadForEachTaskInputsPreservesVariableContainers(t *testing.T) {
	for _, tc := range []struct {
		name   string
		config string
	}{
		{
			name: "for-each task reference",
			config: `bundle:
  name: foreach
variables:
  each:
    type: complex
    default:
      inputs: '["item"]'
      task:
        task_key: inner
resources:
  jobs:
    fan:
      tasks:
        - task_key: fan
          for_each_task: ${var.each}
`,
		},
		{
			name: "task reference",
			config: `bundle:
  name: foreach
variables:
  task:
    type: complex
    default:
      task_key: fan
      for_each_task:
        inputs: '["item"]'
        task:
          task_key: inner
resources:
  jobs:
    fan:
      tasks:
        - ${var.task}
`,
		},
		{
			name: "task list reference",
			config: `bundle:
  name: foreach
variables:
  tasks:
    type: complex
    default:
      - task_key: fan
        for_each_task:
          inputs: '["item"]'
          task:
            task_key: inner
resources:
  jobs:
    fan:
      tasks: ${var.tasks}
`,
		},
		{
			name: "job reference",
			config: `bundle:
  name: foreach
variables:
  job:
    type: complex
    default:
      tasks:
        - task_key: fan
          for_each_task:
            inputs: '["item"]'
            task:
              task_key: inner
resources:
  jobs:
    fan: ${var.job}
`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, diags := LoadFromBytes("databricks.yml", []byte(tc.config))
			require.NoError(t, diags.Error())
			require.NotNil(t, root)
		})
	}
}

func TestInitializeVariables(t *testing.T) {
	fooDefault := "abc"
	root := &Root{
		Variables: map[string]*variable.Variable{
			"foo": {
				Default:     fooDefault,
				Description: "an optional variable since default is defined",
			},
			"bar": {
				Description: "a required variable",
			},
		},
	}

	err := root.InitializeVariables([]string{"foo=123", "bar=456"})
	assert.NoError(t, err)
	assert.Equal(t, "123", root.Variables["foo"].Value)
	assert.Equal(t, "456", root.Variables["bar"].Value)
	assert.Equal(t, map[string]variable.Provenance{
		"foo": {Winner: variable.Origin{Kind: variable.OriginFlag}},
		"bar": {Winner: variable.Origin{Kind: variable.OriginFlag}},
	}, root.VariableProvenance())
}

func TestInitializeVariablesWithAnEqualSignInValue(t *testing.T) {
	root := &Root{
		Variables: map[string]*variable.Variable{
			"foo": {
				Description: "a variable called foo",
			},
		},
	}

	err := root.InitializeVariables([]string{"foo=123=567"})
	assert.NoError(t, err)
	assert.Equal(t, "123=567", root.Variables["foo"].Value)
}

func TestInitializeVariablesInvalidFormat(t *testing.T) {
	root := &Root{
		Variables: map[string]*variable.Variable{
			"foo": {
				Description: "a variable called foo",
			},
		},
	}

	err := root.InitializeVariables([]string{"foo"})
	assert.ErrorContains(t, err, "unexpected flag value for variable assignment: foo")
}

func TestInitializeVariablesUndefinedVariables(t *testing.T) {
	root := &Root{
		Variables: map[string]*variable.Variable{
			"foo": {
				Description: "A required variable",
			},
		},
	}

	err := root.InitializeVariables([]string{"bar=567"})
	assert.ErrorContains(t, err, "variable bar has not been defined")
}

func TestRootMergeTargetOverridesWithMode(t *testing.T) {
	root := &Root{
		Bundle: Bundle{},
		Targets: map[string]*Target{
			"development": {
				Mode: Development,
			},
		},
	}
	require.NoError(t, root.initializeDynamicValue())
	_, err := root.MergeTargetOverrides("development", nil)
	require.NoError(t, err)
	assert.Equal(t, Development, root.Bundle.Mode)
}

func TestInitializeComplexVariablesViaFlagIsNotAllowed(t *testing.T) {
	root := &Root{
		Variables: map[string]*variable.Variable{
			"foo": {
				Type: variable.VariableTypeComplex,
			},
		},
	}

	err := root.InitializeVariables([]string{"foo=123"})
	assert.ErrorContains(t, err, "setting variables of complex type via --var flag is not supported: foo")
}

func TestRootMergeTargetOverridesWithVariables(t *testing.T) {
	root := &Root{
		Bundle: Bundle{},
		Variables: map[string]*variable.Variable{
			"foo": {
				Default:     "foo",
				Description: "foo var",
			},
			"foo2": {
				Default:     "foo2",
				Description: "foo2 var",
			},
			"complex": {
				Type:        variable.VariableTypeComplex,
				Description: "complex var",
				Default: map[string]any{
					"key": "value",
				},
			},
		},
		Targets: map[string]*Target{
			"development": {
				Variables: map[string]*variable.TargetVariable{
					"foo": {
						Default:     "bar",
						Description: "wrong",
					},
					"complex": {
						Type:        "wrong",
						Description: "wrong",
						Default: map[string]any{
							"key1": "value1",
						},
					},
				},
			},
		},
	}
	require.NoError(t, root.initializeDynamicValue())
	_, err := root.MergeTargetOverrides("development", nil)
	require.NoError(t, err)
	assert.Equal(t, "bar", root.Variables["foo"].Default)
	assert.Equal(t, "foo var", root.Variables["foo"].Description)

	assert.Equal(t, "foo2", root.Variables["foo2"].Default)
	assert.Equal(t, "foo2 var", root.Variables["foo2"].Description)

	assert.Equal(t, map[string]any{
		"key1": "value1",
	}, root.Variables["complex"].Default)
	assert.Equal(t, "complex var", root.Variables["complex"].Description)
}

func TestRootMergeTargetOverridesRecordsTargetDefaults(t *testing.T) {
	root, diags := LoadFromBytes("databricks.yml", []byte(`variables:
  with_default:
    default: base
  without_default:
    description: no bundle default
  not_overridden:
    default: base
  lookup_override:
    default: base
targets:
  dev:
    variables:
      with_default: dev
      without_default: dev
      lookup_override:
        lookup:
          cluster: some-cluster
`))
	require.NoError(t, diags.Error())
	_, err := root.MergeTargetOverrides("dev", nil)
	require.NoError(t, err)

	assert.Equal(t, &variable.Provenance{
		Winner:          variable.Origin{Kind: variable.OriginTargetOverride, File: "databricks.yml", Line: 13, Column: 21},
		ReplacedDefault: &variable.OriginLocation{File: "databricks.yml", Line: 3, Column: 14},
	}, root.TargetOverrideProvenance("with_default"))
	assert.Equal(t, &variable.Provenance{
		Winner: variable.Origin{Kind: variable.OriginTargetOverride, File: "databricks.yml", Line: 14, Column: 24},
	}, root.TargetOverrideProvenance("without_default"))
	assert.Equal(t, &variable.Provenance{
		Winner:          variable.Origin{Kind: variable.OriginLookup, File: "databricks.yml", Line: 17, Column: 11},
		ReplacedDefault: &variable.OriginLocation{File: "databricks.yml", Line: 9, Column: 14},
	}, root.TargetOverrideProvenance("lookup_override"))
	assert.Nil(t, root.TargetOverrideProvenance("not_overridden"))
}

func TestUpdateWithDynamicValueKeepsVariableProvenance(t *testing.T) {
	root, diags := LoadFromBytes("databricks.yml", []byte("variables:\n  foo:\n    default: base\n"))
	require.NoError(t, diags.Error())
	root.RecordVariableProvenance("foo", variable.Provenance{Winner: variable.Origin{Kind: variable.OriginFlag}})
	root.recordTargetOverride("foo", variable.OriginTargetOverride, dyn.InvalidValue, dyn.V("dev"))

	// ToTyped zeroes the whole struct, unexported fields included.
	require.NoError(t, root.updateWithDynamicValue(root.Value()))

	assert.Equal(t, map[string]variable.Provenance{
		"foo": {Winner: variable.Origin{Kind: variable.OriginFlag}},
	}, root.VariableProvenance())
	assert.Equal(t, &variable.Provenance{
		Winner: variable.Origin{Kind: variable.OriginTargetOverride},
	}, root.TargetOverrideProvenance("foo"))
}

func TestIsFullVariableOverrideDef(t *testing.T) {
	testCases := []struct {
		value    dyn.Value
		expected bool
	}{
		{
			value: dyn.V(map[string]dyn.Value{
				"type":        dyn.V("string"),
				"default":     dyn.V("foo"),
				"description": dyn.V("foo var"),
			}),
			expected: true,
		},
		{
			value: dyn.V(map[string]dyn.Value{
				"type":        dyn.V("string"),
				"lookup":      dyn.V("foo"),
				"description": dyn.V("foo var"),
			}),
			expected: false,
		},
		{
			value: dyn.V(map[string]dyn.Value{
				"type":    dyn.V("string"),
				"default": dyn.V("foo"),
			}),
			expected: true,
		},
		{
			value: dyn.V(map[string]dyn.Value{
				"type":   dyn.V("string"),
				"lookup": dyn.V("foo"),
			}),
			expected: false,
		},
		{
			value: dyn.V(map[string]dyn.Value{
				"description": dyn.V("string"),
				"default":     dyn.V("foo"),
			}),
			expected: true,
		},
		{
			value: dyn.V(map[string]dyn.Value{
				"description": dyn.V("string"),
				"lookup":      dyn.V("foo"),
			}),
			expected: true,
		},
		{
			value: dyn.V(map[string]dyn.Value{
				"default": dyn.V("foo"),
			}),
			expected: true,
		},
		{
			value: dyn.V(map[string]dyn.Value{
				"lookup": dyn.V("foo"),
			}),
			expected: true,
		},
		{
			value: dyn.V(map[string]dyn.Value{
				"type": dyn.V("string"),
			}),
			expected: false,
		},
		{
			value: dyn.V(map[string]dyn.Value{
				"type":        dyn.V("string"),
				"default":     dyn.V("foo"),
				"description": dyn.V("foo var"),
				"lookup":      dyn.V("foo"),
			}),
			expected: false,
		},
	}

	for i, tc := range testCases {
		assert.Equal(t, tc.expected, isFullVariableOverrideDef(tc.value), "test case %d", i)
	}
}

func TestIsLegacyVariableOverrideDef(t *testing.T) {
	m := func(kv ...string) dyn.Value {
		out := map[string]dyn.Value{}
		for _, k := range kv {
			out[k] = dyn.V("x")
		}
		return dyn.V(out)
	}

	testCases := []struct {
		name     string
		value    dyn.Value
		expected bool
	}{
		{"string", dyn.V("x"), false},
		{"sequence", dyn.V([]dyn.Value{dyn.V("x")}), false},
		{"nil", dyn.NilValue, false},
		// Normalization reads an empty map as a definition with no fields.
		{"empty map", m(), true},
		{"default with unknown key", m("default", "workers"), true},
		{"lookup with unknown key", m("lookup", "workers"), true},
		{"default and sensitive", m("default", "sensitive"), true},
		{"sensitive only", m("sensitive"), true},
		{"description and sensitive", m("description", "sensitive"), true},
		{"type only", m("type"), true},
		{"value only", m("value"), true},
		{"unknown key only", m("workers"), false},
		{"sensitive with unknown key", m("sensitive", "workers"), false},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.expected, isLegacyVariableOverrideDef(tc.value))
		})
	}
}

func TestVariableDefinitionKeys(t *testing.T) {
	assert.ElementsMatch(t, []string{"type", "default", "description", "sensitive", "value", "lookup"}, variableDefinitionKeys())
}

func TestLoadFromBytesKeepsDuplicateKeyWarningOnError(t *testing.T) {
	const duplicate = "bundle:\n  name: a\n  name: b\n"
	tests := []struct {
		name  string
		input string
		error string
	}{
		{
			name:  "scalar targets",
			input: duplicate + "targets: foo\n",
			error: "expected map, found string",
		},
		{
			name:  "duplicate merge key",
			input: duplicate + "x: &x {a: 1}\ny:\n  <<: *x\n  <<: *x\n",
			error: "duplicate YAML merge key",
		},
		{
			name:  "invalid key",
			input: duplicate + "tags: {7: x}\n",
			error: "invalid key tag: !!int",
		},
		{
			name:  "rewrite of target variables",
			input: duplicate + "targets:\n  dev:\n    variables: foo\n",
			error: "failed to rewrite",
		},
		{
			name:  "for-each array reference",
			input: duplicate + "resources:\n  jobs:\n    fan:\n      tasks:\n        - for_each_task:\n            inputs: [\"${var.item}\"]\n",
			error: "variable reference ${var.item} in a YAML array",
		},
		{
			name:  "for-each JSON encoding",
			input: duplicate + "resources:\n  jobs:\n    fan:\n      tasks:\n        - for_each_task:\n            inputs: [.nan]\n",
			error: "json: unsupported value: NaN",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, diags := LoadFromBytes("databricks.yml", []byte(tc.input))
			require.ErrorContains(t, diags.Error(), tc.error)
			var ids []diag.ID
			for _, d := range diags {
				ids = append(ids, d.ID)
			}
			assert.Contains(t, ids, diag.YAMLDuplicateKey)
		})
	}
}

func TestNonFiniteFloatErrors(t *testing.T) {
	v := dyn.V(map[string]dyn.Value{
		"ok":     dyn.V(1.5),
		"inf":    dyn.V(math.Inf(1)),
		"string": dyn.V("+Inf"),
		"seq":    dyn.V([]dyn.Value{dyn.V(0.0), dyn.V(math.Inf(-1))}),
		"map":    dyn.V(map[string]dyn.Value{"nan": dyn.V(math.NaN())}),
	})

	var got []string
	for _, d := range NonFiniteFloatErrors(v) {
		assert.Equal(t, diag.Error, d.Severity)
		require.Len(t, d.Paths, 1)
		got = append(got, d.Paths[0].String()+": "+d.Summary)
	}
	assert.ElementsMatch(t, []string{
		"inf: +Inf is not supported: numbers must be finite",
		"seq[1]: -Inf is not supported: numbers must be finite",
		"map.nan: NaN is not supported: numbers must be finite",
	}, got)
}
