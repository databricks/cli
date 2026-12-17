package mutator

import (
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/variable"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/structs/structvar"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// configWithVariable returns a configuration that has the variable with name "foo".
func configWithVariable(v *variable.Variable) *config.Root {
	return &config.Root{Variables: map[string]*variable.Variable{"foo": v}}
}

func TestSetVariableFromProcessEnvVar(t *testing.T) {
	defaultVal := "default"
	variable := variable.Variable{
		Description: "a test variable",
		Default:     defaultVal,
	}

	// set value for variable as an environment variable
	t.Setenv("BUNDLE_VAR_foo", "process-env")
	cfg := configWithVariable(&variable)

	err := setVariable(t.Context(), cfg, &variable, "foo", structvar.View{})
	require.NoError(t, err)
	assert.Equal(t, "process-env", variable.Value)
}

func TestSetVariableUsingDefaultValue(t *testing.T) {
	defaultVal := "default"
	variable := variable.Variable{
		Description: "a test variable",
		Default:     defaultVal,
	}

	cfg := configWithVariable(&variable)

	err := setVariable(t.Context(), cfg, &variable, "foo", structvar.View{})
	require.NoError(t, err)
	assert.Equal(t, "default", variable.Value)
}

func TestSetVariableWhenAlreadyAValueIsAssigned(t *testing.T) {
	defaultVal := "default"
	val := "assigned-value"
	variable := variable.Variable{
		Description: "a test variable",
		Default:     defaultVal,
		Value:       val,
	}

	// since a value is already assigned to the variable, it would not be overridden
	// by the default value
	cfg := configWithVariable(&variable)

	err := setVariable(t.Context(), cfg, &variable, "foo", structvar.View{})
	require.NoError(t, err)
	assert.Equal(t, "assigned-value", variable.Value)
}

func TestSetVariableEnvVarValueDoesNotOverridePresetValue(t *testing.T) {
	defaultVal := "default"
	val := "assigned-value"
	variable := variable.Variable{
		Description: "a test variable",
		Default:     defaultVal,
		Value:       val,
	}

	// set value for variable as an environment variable
	t.Setenv("BUNDLE_VAR_foo", "process-env")

	// since a value is already assigned to the variable, it would not be overridden
	// by the value from environment
	cfg := configWithVariable(&variable)

	err := setVariable(t.Context(), cfg, &variable, "foo", structvar.View{})
	require.NoError(t, err)
	assert.Equal(t, "assigned-value", variable.Value)
}

func TestSetVariablesErrorsIfAValueCouldNotBeResolved(t *testing.T) {
	variable := variable.Variable{
		Description: "a test variable with no default",
	}

	// fails because we could not resolve a value for the variable
	cfg := configWithVariable(&variable)

	err := setVariable(t.Context(), cfg, &variable, "foo", structvar.View{})
	assert.ErrorContains(t, err, "no value assigned to required variable foo. Variables are usually assigned in databricks.yml, and they can be overridden using \"--var\", the BUNDLE_VAR_foo environment variable, or .databricks/bundle/<target>/variable-overrides.json")
}

func TestSetVariablesMutator(t *testing.T) {
	defaultValForA := "default-a"
	defaultValForB := "default-b"
	valForC := "assigned-val-c"
	b := &bundle.Bundle{
		Config: config.Root{
			Variables: map[string]*variable.Variable{
				"a": {
					Description: "resolved to default value",
					Default:     defaultValForA,
				},
				"b": {
					Description: "resolved from environment variables",
					Default:     defaultValForB,
				},
				"c": {
					Description: "has already been assigned a value",
					Value:       valForC,
				},
			},
		},
	}

	t.Setenv("BUNDLE_VAR_b", "env-var-b")

	diags := bundle.Apply(t.Context(), b, SetVariables())
	require.NoError(t, diags.Error())
	assert.Equal(t, "default-a", b.Config.Variables["a"].Value)
	assert.Equal(t, "env-var-b", b.Config.Variables["b"].Value)
	assert.Equal(t, "assigned-val-c", b.Config.Variables["c"].Value)

	assert.Equal(t, map[string]variable.Provenance{
		"a": {Winner: variable.Origin{Kind: variable.OriginBundleDefault}},
		"b": {Winner: variable.Origin{Kind: variable.OriginEnvironment}},
	}, b.Config.VariableProvenance())
}

func TestSetComplexVariablesViaEnvVariablesIsNotAllowed(t *testing.T) {
	defaultVal := "default"
	variable := variable.Variable{
		Description: "a test variable",
		Default:     defaultVal,
		Type:        variable.VariableTypeComplex,
	}

	// set value for variable as an environment variable
	t.Setenv("BUNDLE_VAR_foo", "process-env")

	cfg := configWithVariable(&variable)

	err := setVariable(t.Context(), cfg, &variable, "foo", structvar.View{})
	assert.ErrorContains(t, err, "setting via environment variables (BUNDLE_VAR_foo) is not supported for complex variable foo")
}

func TestAssignVariableOrigin(t *testing.T) {
	atFile := []diag.Location{{File: "variable-overrides.json", Line: 2, Column: 28}}
	fromFile := "from-file"
	fileDefault := structvar.NewView(&fromFile, nil, (*structvar.Locations)(nil).WithLocations(atFile))
	targetDefault := &variable.Provenance{
		Winner: variable.Origin{Kind: variable.OriginTargetOverride, File: "targets.yml", Line: 4, Column: 17},
	}

	tests := []struct {
		name          string
		variable      variable.Variable
		env           string
		fileDefault   structvar.View
		targetDefault *variable.Provenance
		want          *variable.Provenance
	}{
		{
			name:     "already assigned, such as with --var",
			variable: variable.Variable{Default: "default", Value: "assigned"},
			env:      "from-env",
		},
		{
			name:          "environment wins over the overrides file and the target",
			variable:      variable.Variable{Default: "default"},
			env:           "from-env",
			fileDefault:   fileDefault,
			targetDefault: targetDefault,
			want:          &variable.Provenance{Winner: variable.Origin{Kind: variable.OriginEnvironment}},
		},
		{
			name:     "lookup is recorded later, by ResolveLookupVariables",
			variable: variable.Variable{Lookup: &variable.Lookup{Cluster: "some-cluster"}},
		},
		{
			name:          "overrides file wins over the target",
			variable:      variable.Variable{Default: "default"},
			fileDefault:   fileDefault,
			targetDefault: targetDefault,
			want: &variable.Provenance{
				Winner: variable.Origin{Kind: variable.OriginOverridesFile, File: "variable-overrides.json", Line: 2, Column: 28},
			},
		},
		{
			name:          "target override",
			variable:      variable.Variable{Default: "default"},
			targetDefault: targetDefault,
			want:          targetDefault,
		},
		{
			name:     "bundle default",
			variable: variable.Variable{Default: "default"},
			want: &variable.Provenance{
				Winner: variable.Origin{Kind: variable.OriginBundleDefault, File: "databricks.yml", Line: 3, Column: 14},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			if tc.env != "" {
				ctx = env.Set(ctx, "BUNDLE_VAR_foo", tc.env)
			}
			cfg, diags := config.LoadFromBytes("databricks.yml", []byte("variables:\n  foo:\n    default: default\n"))
			require.NoError(t, diags.Error())

			got, err := assignVariable(ctx, cfg, &tc.variable, "foo", tc.fileDefault, tc.targetDefault)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}
