package generate

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/databricks/cli/bundle/config/mutator"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/dynvar"
)

type secretValueFile struct {
	path string
	data []byte
}

func prepareSecretValue(root, target, key string, value, existingVariables dyn.Value, force bool) (dyn.Value, dyn.Value, *secretValueFile, error) {
	secret, ok := value.Get("value").AsString()
	if !ok {
		return dyn.InvalidValue, dyn.InvalidValue, nil, errors.New("the secret read API did not return its value")
	}
	variable := key + "_value"
	reference, ok := dynvar.PureReferenceToPath("${var." + variable + "}")
	if !ok || !reference.Equal(dyn.NewPath(dyn.Key("var"), dyn.Key(variable))) {
		variable = fmt.Sprintf("generated_secret_%x", key)
	}
	overridesPath := filepath.Join(root, mutator.VariableOverridesPath(target))
	values := make(map[string]json.RawMessage)
	existing, err := os.ReadFile(overridesPath)
	if err == nil {
		if err := json.Unmarshal(existing, &values); err != nil || values == nil {
			return dyn.InvalidValue, dyn.InvalidValue, nil, fmt.Errorf("cannot merge secret variable into %s: expected a JSON object", filepath.ToSlash(overridesPath))
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return dyn.InvalidValue, dyn.InvalidValue, nil, err
	}
	_, exists := values[variable]
	if !force && (exists || existingVariables.Get(variable).IsValid()) {
		return dyn.InvalidValue, dyn.InvalidValue, nil, fmt.Errorf("variable %q already exists in the bundle configuration or local overrides; choose a different --key or use --force to overwrite it", variable)
	}
	values[variable], err = json.Marshal(secret)
	if err != nil {
		return dyn.InvalidValue, dyn.InvalidValue, nil, err
	}
	data, err := json.MarshalIndent(values, "", "  ")
	if err != nil {
		return dyn.InvalidValue, dyn.InvalidValue, nil, err
	}
	value, err = dyn.Set(value, "value", dyn.V("${"+dyn.NewPath(dyn.Key("var"), dyn.Key(variable)).String()+"}"))
	if err != nil {
		return dyn.InvalidValue, dyn.InvalidValue, nil, err
	}
	variables := dyn.V(map[string]dyn.Value{variable: dyn.V(map[string]dyn.Value{"description": dyn.V("Value for generated secret " + key)})})
	return value, variables, &secretValueFile{path: overridesPath, data: data}, nil
}
