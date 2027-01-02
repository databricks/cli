package mutator

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/variable"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/convert"
	"github.com/databricks/cli/libs/env"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSetVariableFromProcessEnvVar(t *testing.T) {
	defaultVal := "default"
	variable := variable.Variable{
		Description: "a test variable",
		Default:     defaultVal,
	}

	// set value for variable as an environment variable
	t.Setenv("BUNDLE_VAR_foo", "process-env")
	v, err := convert.FromTyped(variable, dyn.NilValue)
	require.NoError(t, err)

	v, err = setVariable(t.Context(), v, &variable, "foo", dyn.NilValue, "databricks.yml", ".databricks/bundle/<target>/variable-overrides.json")
	require.NoError(t, err)

	err = convert.ToTyped(&variable, v)
	require.NoError(t, err)
	assert.Equal(t, "process-env", variable.Value)
}

func TestSetVariableUsingDefaultValue(t *testing.T) {
	defaultVal := "default"
	variable := variable.Variable{
		Description: "a test variable",
		Default:     defaultVal,
	}

	v, err := convert.FromTyped(variable, dyn.NilValue)
	require.NoError(t, err)

	v, err = setVariable(t.Context(), v, &variable, "foo", dyn.NilValue, "databricks.yml", ".databricks/bundle/<target>/variable-overrides.json")
	require.NoError(t, err)

	err = convert.ToTyped(&variable, v)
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
	v, err := convert.FromTyped(variable, dyn.NilValue)
	require.NoError(t, err)

	v, err = setVariable(t.Context(), v, &variable, "foo", dyn.NilValue, "databricks.yml", ".databricks/bundle/<target>/variable-overrides.json")
	require.NoError(t, err)

	err = convert.ToTyped(&variable, v)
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
	v, err := convert.FromTyped(variable, dyn.NilValue)
	require.NoError(t, err)

	v, err = setVariable(t.Context(), v, &variable, "foo", dyn.NilValue, "databricks.yml", ".databricks/bundle/<target>/variable-overrides.json")
	require.NoError(t, err)

	err = convert.ToTyped(&variable, v)
	require.NoError(t, err)
	assert.Equal(t, "assigned-value", variable.Value)
}

func TestSetVariablesErrorsIfAValueCouldNotBeResolved(t *testing.T) {
	variable := variable.Variable{
		Description: "a test variable with no default",
	}

	// fails because we could not resolve a value for the variable
	v, err := convert.FromTyped(variable, dyn.NilValue)
	require.NoError(t, err)

	_, err = setVariable(t.Context(), v, &variable, "foo", dyn.NilValue, "databricks.yml", ".databricks/bundle/<target>/variable-overrides.json")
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

	// The origins outlive the mutator's conversions of the typed configuration.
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

	v, err := convert.FromTyped(variable, dyn.NilValue)
	require.NoError(t, err)

	_, err = setVariable(t.Context(), v, &variable, "foo", dyn.NilValue, "databricks.yml", ".databricks/bundle/<target>/variable-overrides.json")
	assert.ErrorContains(t, err, "setting via environment variables (BUNDLE_VAR_foo) is not supported for complex variable foo")
}

func TestAssignVariableOrigin(t *testing.T) {
	atDefault := []diag.Location{{File: "databricks.yml", Line: 10, Column: 14}}
	atFile := []diag.Location{{File: "variable-overrides.json", Line: 2, Column: 28}}
	targetDefault := &variable.Provenance{
		Winner: variable.Origin{Kind: variable.OriginTargetOverride, File: "targets.yml", Line: 4, Column: 17},
	}

	tests := []struct {
		name          string
		variable      variable.Variable
		env           string
		fileDefault   dyn.Value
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
			fileDefault:   dyn.NewValue("from-file", atFile),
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
			fileDefault:   dyn.NewValue("from-file", atFile),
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
				Winner: variable.Origin{Kind: variable.OriginBundleDefault, File: "databricks.yml", Line: 10, Column: 14},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			if tc.env != "" {
				ctx = env.Set(ctx, "BUNDLE_VAR_foo", tc.env)
			}
			v := dyn.V(map[string]dyn.Value{"default": dyn.NewValue("default", atDefault)})

			_, got, err := assignVariable(ctx, v, &tc.variable, "foo", tc.fileDefault, tc.targetDefault, "databricks.yml", ".databricks/bundle/<target>/variable-overrides.json")
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestReadVariablesFromFileOfSelectedFile(t *testing.T) {
	dir := t.TempDir()
	write := func(cacheDir, value string) {
		path := filepath.Join(dir, ".databricks", cacheDir, "dev", "variable-overrides.json")
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(`{"foo": "`+value+`"}`), 0o644))
	}
	write("bundle", "conventional")
	write("bundle-custom.json", "selected")

	b := &bundle.Bundle{BundleRootPath: dir, SelectedConfigFile: filepath.Join(dir, "custom.json")}
	v, diags := readVariablesFromFile(b, "dev")
	require.Empty(t, diags)
	assert.Equal(t, "selected", v.Get("foo").MustString())
}
