package mutator

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config/variable"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/jsonloader"
	"github.com/databricks/cli/libs/env"
)

// VariableEnvPrefix prefixes the environment variable that sets a bundle variable.
const VariableEnvPrefix = "BUNDLE_VAR_"

type setVariables struct{}

func SetVariables() bundle.Mutator {
	return &setVariables{}
}

func (m *setVariables) Name() string {
	return "SetVariables"
}

// VariableOverridesPath is the bundle-relative path of the file that sets a target's variables.
func VariableOverridesPath(b *bundle.Bundle, target string) string {
	return ".databricks/" + b.CacheDirName() + "/" + target + "/variable-overrides.json"
}

// setVariable assigns the value of a variable from its inputs. See assignVariable.
func setVariable(ctx context.Context, v dyn.Value, variable *variable.Variable, name string, fileDefault dyn.Value, rootFileName, overridesPath string) (dyn.Value, error) {
	nv, _, err := assignVariable(ctx, v, variable, name, fileDefault, nil, rootFileName, overridesPath)
	return nv, err
}

// assignVariable is setVariable that also returns the origin of the value it assigns,
// or nil when it assigns nothing. targetDefault is the default set by a target
// override, if any.
func assignVariable(ctx context.Context, v dyn.Value, vr *variable.Variable, name string, fileDefault dyn.Value, targetDefault *variable.Provenance, rootFileName, overridesPath string) (dyn.Value, *variable.Provenance, error) {
	// case: variable already has value initialized, so skip
	if vr.HasValue() {
		return v, nil, nil
	}

	// case: read and set variable value from process environment
	envVarName := VariableEnvPrefix + name
	if val, ok := env.Lookup(ctx, envVarName); ok {
		if vr.IsComplex() {
			return dyn.InvalidValue, nil, fmt.Errorf(`setting via environment variables (%s) is not supported for complex variable %s`, envVarName, name)
		}

		v, err := dyn.Set(v, "value", dyn.V(val))
		if err != nil {
			return dyn.InvalidValue, nil, fmt.Errorf(`failed to assign value "%s" to variable %s from environment variable %s with error: %v`, val, name, envVarName, err) //nolint:errorlint // runs inside dyn.Map, which drops wrapped no-such-key errors
		}
		return v, &variable.Provenance{Winner: variable.Origin{Kind: variable.OriginEnvironment}}, nil
	}

	// case: Defined a variable for named lookup for a resource
	// It will be resolved later in ResolveResourceReferences mutator
	if vr.Lookup != nil {
		return v, nil, nil
	}

	// case: Set the variable to the default value from the variable file
	if fileDefault.Kind() != dyn.KindInvalid && fileDefault.Kind() != dyn.KindNil {
		hasComplexType := vr.IsComplex()
		hasComplexValue := fileDefault.Kind() == dyn.KindMap || fileDefault.Kind() == dyn.KindSequence

		if hasComplexType && !hasComplexValue {
			return dyn.InvalidValue, nil, fmt.Errorf(`variable %s is of type complex, but the value in the variable file is not a complex type`, name)
		}
		if !hasComplexType && hasComplexValue {
			return dyn.InvalidValue, nil, fmt.Errorf(`variable %s is not of type complex, but the value in the variable file is a complex type`, name)
		}

		v, err := dyn.Set(v, "value", fileDefault)
		if err != nil {
			return dyn.InvalidValue, nil, fmt.Errorf(`failed to assign default value from variable file to variable %s with error: %v`, name, err) //nolint:errorlint // runs inside dyn.Map, which drops wrapped no-such-key errors
		}

		return v, &variable.Provenance{Winner: variable.OriginAt(variable.OriginOverridesFile, fileDefault)}, nil
	}

	// case: Set the variable to its default value
	if vr.HasDefault() {
		vDefault, err := dyn.Get(v, "default")
		if err != nil {
			return dyn.InvalidValue, nil, fmt.Errorf(`failed to get default value from config "%s" for variable %s with error: %v`, vr.Default, name, err) //nolint:errorlint // runs inside dyn.Map, which drops wrapped no-such-key errors
		}

		v, err := dyn.Set(v, "value", vDefault)
		if err != nil {
			return dyn.InvalidValue, nil, fmt.Errorf(`failed to assign default value from config "%s" to variable %s with error: %v`, vr.Default, name, err) //nolint:errorlint // runs inside dyn.Map, which drops wrapped no-such-key errors
		}
		if targetDefault != nil {
			return v, targetDefault, nil
		}
		return v, &variable.Provenance{Winner: variable.OriginAt(variable.OriginBundleDefault, vDefault)}, nil
	}

	// We should have had a value to set for the variable at this point.
	return dyn.InvalidValue, nil, fmt.Errorf(`no value assigned to required variable %s. Variables are usually assigned in %s, and they can be overridden using "--var", the %s environment variable, or %s`, name, rootFileName, VariableEnvPrefix+name, overridesPath)
}

func readVariablesFromFile(b *bundle.Bundle, target string) (dyn.Value, diag.Diagnostics) {
	var diags diag.Diagnostics

	filePath := filepath.Join(b.BundleRootPath, VariableOverridesPath(b, target))
	if _, err := os.Stat(filePath); err != nil {
		return dyn.InvalidValue, nil
	}

	f, err := os.ReadFile(filePath)
	if err != nil {
		return dyn.InvalidValue, diag.FromErr(fmt.Errorf("failed to read variables file: %w", err))
	}

	val, err := jsonloader.LoadJSON(f, filePath)
	if err != nil {
		return dyn.InvalidValue, diag.FromErr(fmt.Errorf("failed to parse variables file %s: %w", filepath.ToSlash(filePath), err))
	}

	if val.Kind() != dyn.KindMap {
		return dyn.InvalidValue, diags.Append(diag.Diagnostic{
			Severity: diag.Error,
			Summary:  fmt.Sprintf("failed to parse variables file %s: invalid format", filepath.ToSlash(filePath)),
			Detail:   "Variables file must be a JSON object with the following format:\n{\"var1\": \"value1\", \"var2\": \"value2\"}",
		})
	}

	return val, nil
}

func (m *setVariables) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	defaults, diags := readVariablesFromFile(b, b.Config.Bundle.Target)
	if diags.HasError() {
		return diags
	}
	err := b.Config.Mutate(func(v dyn.Value) (dyn.Value, error) {
		return dyn.Map(v, "variables", dyn.Foreach(func(p dyn.Path, variable dyn.Value) (dyn.Value, error) {
			name := p[1].Key()
			v, ok := b.Config.Variables[name]
			if !ok {
				return dyn.InvalidValue, fmt.Errorf(`variable "%s" is not defined`, name)
			}

			fileDefault, _ := dyn.Get(defaults, name)
			nv, prov, err := assignVariable(ctx, variable, v, name, fileDefault, b.Config.TargetOverrideProvenance(name), b.RootConfigFileName(), VariableOverridesPath(b, "<target>"))
			if prov != nil {
				b.Config.RecordVariableProvenance(name, *prov)
			}
			return nv, err
		}))
	})

	return diags.Extend(diag.FromErr(err))
}
