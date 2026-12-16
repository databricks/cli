package dresources

import (
	"testing"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/config/variable"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRedactSensitiveConfigValues(t *testing.T) {
	secrets := map[string]*resources.Secret{
		"s": {Secret: catalog.Secret{Name: "s", Value: "top-secret"}},
	}

	tests := []struct {
		name     string
		root     config.Root
		expected map[string]any
	}{
		{
			name: "sensitive variables are redacted, default included, others are not",
			root: config.Root{
				Variables: map[string]*variable.Variable{
					"catalog": {Default: "main", Value: "main"},
					"count":   {Default: 1, Value: 1},
					"secret":  {Sensitive: new(true), Value: "top-secret"},
					"header":  {Sensitive: new(true), Default: "Bearer top-secret", Value: "Bearer top-secret"},
				},
				Resources: config.Resources{Secrets: secrets},
			},
			expected: map[string]any{
				"catalog": map[string]any{"default": "main", "value": "main"},
				"count":   map[string]any{"default": int64(1), "value": int64(1)},
				"secret":  map[string]any{"sensitive": true, "value": "[redacted]"},
				"header":  map[string]any{"sensitive": true, "default": "[redacted]", "value": "[redacted]"},
			},
		},
		{
			name: "sensitive variables are redacted without sensitive resource fields",
			root: config.Root{
				Variables: map[string]*variable.Variable{
					"catalog": {Default: "main", Value: "main"},
					"secret":  {Sensitive: new(true), Value: "top-secret"},
				},
			},
			expected: map[string]any{
				"catalog": map[string]any{"default": "main", "value": "main"},
				"secret":  map[string]any{"sensitive": true, "value": "[redacted]"},
			},
		},
		{
			name: "sensitive variables of any type are redacted",
			root: config.Root{
				Variables: map[string]*variable.Variable{
					"map":  {Sensitive: new(true), Type: variable.VariableTypeComplex, Default: map[string]any{"token": "top-secret"}, Value: map[string]any{"token": "top-secret"}},
					"list": {Sensitive: new(true), Type: variable.VariableTypeComplex, Value: []any{"top-secret"}},
					"pin":  {Sensitive: new(true), Default: 1234, Value: 1234},
				},
			},
			expected: map[string]any{
				"map":  map[string]any{"sensitive": true, "type": "complex", "default": "[redacted]", "value": "[redacted]"},
				"list": map[string]any{"sensitive": true, "type": "complex", "value": "[redacted]"},
				"pin":  map[string]any{"sensitive": true, "default": "[redacted]", "value": "[redacted]"},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			require.NoError(t, tc.root.Mutate(func(v dyn.Value) (dyn.Value, error) { return v, nil }))
			sensitive := map[string]bool{}
			for name, variable := range tc.root.Variables {
				if config.IsExplicitlyEnabled(variable.Sensitive) {
					sensitive[name] = true
				}
			}
			v, err := RedactSensitiveConfigValues(&tc.root, sensitive)
			require.NoError(t, err)
			assert.Equal(t, tc.expected, v.Get("variables").AsAny())
			for name, secret := range tc.root.Resources.Secrets {
				assert.Equal(t, "[redacted]", v.Get("resources").Get("secrets").Get(name).Get("value").AsAny())
				// The typed config is left as it was.
				assert.Equal(t, "top-secret", secret.Value)
			}
		})
	}
}
