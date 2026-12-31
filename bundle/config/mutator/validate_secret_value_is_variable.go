package mutator

import (
	"context"
	"fmt"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/dynvar"
)

type validateSecretValueIsVariable struct{}

func ValidateSecretValueIsVariable() bundle.Mutator {
	return &validateSecretValueIsVariable{}
}

func (v *validateSecretValueIsVariable) Name() string {
	return "ValidateSecretValueIsVariable"
}

func (v *validateSecretValueIsVariable) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	var diags diag.Diagnostics

	// Iterate over all secrets in the bundle
	for key := range b.Config.Resources.Secrets {
		p := dyn.NewPath(dyn.Key("resources"), dyn.Key("secrets"), dyn.Key(key), dyn.Key("value"))
		val, err := dyn.GetByPath(b.Config.Value(), p)
		if dyn.IsNoSuchKeyError(err) {
			diags = append(diags, diag.Diagnostic{
				Severity:  diag.Error,
				Summary:   "Secret value must be a string",
				Detail:    fmt.Sprintf(`The secret value for "%s" must be a string.`, key),
				Locations: val.Locations(),
				Paths:     dyn.ToStructPaths(p),
			})
			continue
		}
		if err != nil {
			return diag.FromErr(err)
		}

		valueStr, ok := val.AsString()
		if !ok {
			diags = append(diags, diag.Diagnostic{
				Severity:  diag.Error,
				Summary:   "Secret value must be a string",
				Detail:    fmt.Sprintf(`The secret value for "%s" must be a string.`, key),
				Locations: val.Locations(),
				Paths:     dyn.ToStructPaths(p),
			})
			continue
		}

		// Value must be a variable reference to prevent leaking secrets in config files
		if !dynvar.IsPureVariableReference(valueStr) {
			diags = append(diags, diag.Diagnostic{
				Severity: diag.Error,
				Summary:  "Secret value must be a variable reference",
				Detail: fmt.Sprintf(`The secret value for "%s" must be a variable reference (e.g., ${var.my_secret}).
Plain text secret values are not allowed to prevent leaking secrets in configuration files.
Use bundle variables to pass secret values at deployment time.`, key),
				Locations: val.Locations(),
				Paths:     dyn.ToStructPaths(p),
			})
			continue
		}

		// The value is a variable reference. If it reads a variable's value, check that
		// the variable does not have a default value set. A default value would be stored
		// in plain text in the config file, defeating the purpose of using a variable reference.
		diags = append(diags, v.checkVariableDefault(b, key, valueStr, p, val)...)
	}

	return diags
}

// checkVariableDefault emits an error if valueStr is a pure reference to the value of
// a variable that has a default value set.
func (v *validateSecretValueIsVariable) checkVariableDefault(b *bundle.Bundle, secretKey, valueStr string, p dyn.Path, val dyn.Value) diag.Diagnostics {
	refPath, ok := dynvar.PureReferenceToPath(valueStr)
	if !ok {
		return nil
	}
	varName, ok := referencedVariableName(refPath)
	if !ok {
		return nil
	}

	variable, exists := b.Config.Variables[varName]
	if !exists || variable == nil || !variable.HasDefault() {
		return nil
	}

	// The default path in the dynamic config for the variable's default field.
	defaultPath := dyn.NewPath(dyn.Key("variables"), dyn.Key(varName), dyn.Key("default"))
	defaultVal, err := dyn.GetByPath(b.Config.Value(), defaultPath)
	locations := val.Locations()
	if err == nil {
		locations = append(defaultVal.Locations(), locations...)
	}

	detail := fmt.Sprintf(`The variable "%s" used for the secret "%s" must not have a default value.
A default value is stored in plain text in the configuration file, which defeats the purpose of using a variable reference for a secret.
Remove the default value and pass the secret value at deployment time using "--var", the BUNDLE_VAR_%s environment variable, or a variable overrides file.`, varName, secretKey, varName)
	// A value passed that way never reaches ${variables.<name>.default}.
	if refPath[0].Key() == "variables" && refPath[2].Key() == "default" {
		valueRef := dyn.NewPath(dyn.Key("var"), refPath[1]).Append(refPath[3:]...)
		detail += fmt.Sprintf("\nReference the value as ${%s}: ${%s} reads only the default.", valueRef, refPath)
	}

	return diag.Diagnostics{{
		Severity:  diag.Error,
		Summary:   "Variable used for secret value must not have a default value",
		Detail:    detail,
		Locations: locations,
		Paths:     dyn.ToStructPaths(p),
	}}
}

// referencedVariableName returns the variable that refPath reads: ${var.<name>} or
// ${variables.<name>.value} (its value), or ${variables.<name>.default} (its default), each
// optionally followed by a field of a complex variable.
func referencedVariableName(refPath dyn.Path) (string, bool) {
	switch {
	case len(refPath) >= 2 && refPath[0].Key() == "var":
		return refPath[1].Key(), true
	case len(refPath) >= 3 && refPath[0].Key() == "variables" && (refPath[2].Key() == "value" || refPath[2].Key() == "default"):
		return refPath[1].Key(), true
	}
	return "", false
}
