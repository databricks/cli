package generate

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/bundle/config/mutator"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/dynvar"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPrepareSecretValueUsesLocalOverride(test *testing.T) {
	root := test.TempDir()
	overrides := filepath.Join(root, mutator.VariableOverridesPath("production"))
	require.NoError(test, os.MkdirAll(filepath.Dir(overrides), 0o700))
	require.NoError(test, os.WriteFile(overrides, []byte(`{"other":9007199254740993}`), 0o600))
	value := dyn.V(map[string]dyn.Value{"name": dyn.V("catalog.schema.secret"), "value": dyn.V("test-$${literal}-value")})
	actual, variables, secretFile, err := prepareSecretValue(root, "production", "with.dots", value)
	require.NoError(test, err)
	variable := "generated_secret_776974682e646f7473"
	assert.False(test, variables.Get(variable).Get("default").IsValid())
	assert.Equal(test, "Value for generated secret with.dots", variables.Get(variable).Get("description").MustString())
	reference, ok := dynvar.PureReferenceToPath(actual.Get("value").MustString())
	require.True(test, ok)
	assert.Equal(test, dyn.NewPath(dyn.Key("var"), dyn.Key(variable)), reference)
	assert.Equal(test, overrides, secretFile.path)
	var saved map[string]json.RawMessage
	require.NoError(test, json.Unmarshal(secretFile.data, &saved))
	assert.JSONEq(test, `"test-$${literal}-value"`, string(saved[variable]))
	assert.Equal(test, "9007199254740993", string(saved["other"]))
	existing, err := os.ReadFile(overrides)
	require.NoError(test, err)
	assert.JSONEq(test, `{"other":9007199254740993}`, string(existing))
}

func TestPrepareSecretValueRejectsMalformedOverride(test *testing.T) {
	root := test.TempDir()
	overrides := filepath.Join(root, mutator.VariableOverridesPath("production"))
	require.NoError(test, os.MkdirAll(filepath.Dir(overrides), 0o700))
	require.NoError(test, os.WriteFile(overrides, []byte(`[]`), 0o600))
	_, _, _, err := prepareSecretValue(root, "production", "example", dyn.V(map[string]dyn.Value{"value": dyn.V("test-value")}))
	assert.ErrorContains(test, err, "expected a JSON object")
}

func TestPrepareSecretValueUsesReadableVariableName(test *testing.T) {
	value := dyn.V(map[string]dyn.Value{"value": dyn.V("test-value")})
	actual, variables, _, err := prepareSecretValue(test.TempDir(), "production", "db_password", value)
	require.NoError(test, err)
	assert.Equal(test, "${var.db_password_value}", actual.Get("value").MustString())
	assert.True(test, variables.Get("db_password_value").IsValid())
}

func TestPrepareSecretValueKeysDoNotCollide(test *testing.T) {
	root := test.TempDir()
	value := dyn.V(map[string]dyn.Value{"value": dyn.V("test-value")})
	keys := []string{"with.dots", "with_dots", "with-dots", "with[dots]", "with dots", "变量", "123", "_123", "generated_secret_776974682e646f7473"}
	seen := make(map[string]bool)
	for _, key := range keys {
		actual, _, _, err := prepareSecretValue(root, "production", key, value)
		require.NoError(test, err)
		reference, ok := dynvar.PureReferenceToPath(actual.Get("value").MustString())
		require.True(test, ok)
		require.Len(test, reference, 2)
		assert.Equal(test, "var", reference[0].Key())
		assert.False(test, seen[reference[1].Key()], "duplicate variable for %q", key)
		seen[reference[1].Key()] = true
	}
}
