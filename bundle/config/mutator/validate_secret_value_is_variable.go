package mutator

import (
	"context"
	"fmt"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config/walk"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structvar"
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
	for key, secret := range b.Config.Resources.Secrets {
		p := structpath.NewPath(nil, "resources", "secrets", key, "value")
		locs := b.Config.GetLocationsOfExact(p)
		// An explicit empty value is forced (it is not a reference either, below).
		if secret == nil || (secret.Value == "" && !walk.Forced(secret.ForceSendFields, "Value")) {
			diags = append(diags, diag.Diagnostic{
				Severity:  diag.Error,
				Summary:   "Secret value must be a string",
				Detail:    fmt.Sprintf(`The secret value for "%s" must be a string.`, key),
				Locations: locs,
				Paths:     []*structpath.PathNode{p},
			})
			continue
		}
		valueStr := secret.Value

		// Value must be a variable reference to prevent leaking secrets in config files
		if !structvar.IsPureVariableReference(valueStr) {
			diags = append(diags, diag.Diagnostic{
				Severity: diag.Error,
				Summary:  "Secret value must be a variable reference",
				Detail: fmt.Sprintf(`The secret value for "%s" must be a variable reference (e.g., ${var.my_secret}).
Plain text secret values are not allowed to prevent leaking secrets in configuration files.
Use bundle variables to pass secret values at deployment time.`, key),
				Locations: locs,
				Paths:     []*structpath.PathNode{p},
			})
			continue
		}

		// The value is a variable reference. If it reads a variable's value, check that
		// the variable does not have a default value set. A default value would be stored
		// in plain text in the config file, defeating the purpose of using a variable reference.
		diags = append(diags, v.checkVariableDefault(b, key, valueStr, p, locs)...)
	}

	return diags
}

// checkVariableDefault emits an error if valueStr is a pure reference to the value of
// a variable that has a default value set.
func (v *validateSecretValueIsVariable) checkVariableDefault(b *bundle.Bundle, secretKey, valueStr string, p *structpath.PathNode, valueLocs []diag.Location) diag.Diagnostics {
	refPath, ok := structpath.PureReferenceToPath(valueStr)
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
	defaultPath := structpath.NewPath(nil, "variables", varName, "default")
	locations := append(b.Config.GetLocationsOfExact(defaultPath), valueLocs...)

	detail := fmt.Sprintf(`The variable "%s" used for the secret "%s" must not have a default value.
A default value is stored in plain text in the configuration file, which defeats the purpose of using a variable reference for a secret.
Remove the default value and pass the secret value at deployment time using "--var", the BUNDLE_VAR_%s environment variable, or a variable overrides file.`, varName, secretKey, varName)
	// A value passed that way never reaches ${variables.<name>.default}.
	if refPath.KeyAt(0) == "variables" && refPath.KeyAt(2) == "default" {
		valueRef := structpath.Join(structpath.NewPath(nil, "var", varName), refPath.SkipPrefix(3).AsSlice()...)
		detail += fmt.Sprintf("\nReference the value as ${%s}: ${%s} reads only the default.", valueRef, refPath)
	}

	return diag.Diagnostics{{
		Severity:  diag.Error,
		Summary:   "Variable used for secret value must not have a default value",
		Detail:    detail,
		Locations: locations,
		Paths:     []*structpath.PathNode{p},
	}}
}

// referencedVariableName returns the variable that refPath reads: ${var.<name>} or
// ${variables.<name>.value} (its value), or ${variables.<name>.default} (its default), each
// optionally followed by a field of a complex variable.
func referencedVariableName(refPath *structpath.PathNode) (string, bool) {
	switch {
	case refPath.Len() >= 2 && refPath.KeyAt(0) == "var":
		return refPath.KeyAt(1), true
	case refPath.Len() >= 3 && refPath.KeyAt(0) == "variables" && (refPath.KeyAt(2) == "value" || refPath.KeyAt(2) == "default"):
		return refPath.KeyAt(1), true
	}
	return "", false
}
