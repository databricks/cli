package validation

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const authModeManifest = `{
  "plugins": {
    "analytics": {
      "resources": {
        "required": [
          {"type": "sql_warehouse", "resourceKey": "sql-warehouse", "scope": "sql", "fields": {"id": {"env": "WAREHOUSE_ID"}}},
          {"type": "secret", "resourceKey": "secret", "appOnly": true, "fields": {"scope": {"env": "SECRET_SCOPE"}, "key": {"env": "SECRET_KEY"}}}
        ]
      }
    }
  }
}`

func writeAuthModeProject(t *testing.T, appYAML, bundleYAML string) string {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "appkit.plugins.json"), []byte(authModeManifest), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "app.yaml"), []byte(appYAML), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "databricks.yml"), []byte(bundleYAML), 0o644))
	return dir
}

func TestValidateAuthModes(t *testing.T) {
	const boundSecret = `
resources:
  apps:
    app:
      resources:
        - name: secret
`
	tests := []struct {
		name    string
		appYAML string
		bundle  string
		wantErr string
	}{
		{
			name:    "sp",
			appYAML: "env:\n  - name: WAREHOUSE_ID\n    valueFrom: sql-warehouse\n",
			bundle:  "resources:\n  apps:\n    app:\n      resources:\n        - name: sql-warehouse\n",
		},
		{
			name:    "obo with scope",
			appYAML: "env:\n  - name: WAREHOUSE_ID\n    value: wh1\n",
			bundle:  "resources:\n  apps:\n    app:\n      user_api_scopes:\n        - sql\n",
		},
		{
			name:    "local scope with variable source",
			appYAML: "env:\n  - name: WAREHOUSE_ID\n    value: wh1\n",
			bundle:  "resources:\n  apps:\n    app:\n      source_code_path: ${var.src}\n      user_api_scopes: [sql]\n",
		},
		{
			name:    "local scope before build",
			appYAML: "env:\n  - name: WAREHOUSE_ID\n    value: wh1\n",
			bundle:  "resources:\n  apps:\n    app:\n      source_code_path: ./dist\n      user_api_scopes: [sql]\n",
		},
		{
			name:    "local binding before build",
			appYAML: "env:\n  - name: SECRET_SCOPE\n    value: s\n",
			bundle:  "resources:\n  apps:\n    app:\n      source_code_path: ./dist\n      resources:\n        - name: secret\n",
		},
		{
			name:    "bound with literal value is not obo",
			appYAML: "env:\n  - name: WAREHOUSE_ID\n    value: wh1\n",
			bundle:  "resources:\n  apps:\n    app:\n      resources:\n        - name: sql-warehouse\n",
		},
		{
			name:    "obo missing scope",
			appYAML: "env:\n  - name: WAREHOUSE_ID\n    value: wh1\n",
			bundle:  boundSecret,
			wantErr: `resource "sql-warehouse" is accessed on behalf of the user but its scope "sql" is missing from user_api_scopes in databricks.yml`,
		},
		{
			name:    "local missing scope before build",
			appYAML: "env:\n  - name: WAREHOUSE_ID\n    value: wh1\n",
			bundle:  "resources:\n  apps:\n    app:\n      source_code_path: ./dist\n",
			wantErr: `resource "sql-warehouse" is accessed on behalf of the user but its scope "sql" is missing from user_api_scopes in databricks.yml`,
		},
		{
			name:    "app only not bound",
			appYAML: "env:\n  - name: SECRET_SCOPE\n    value: s\n  - name: SECRET_KEY\n    value: k\n",
			bundle:  "resources:\n  apps:\n    app:\n      user_api_scopes:\n        - sql\n",
			wantErr: `resource "secret" must be bound to the app's service principal in databricks.yml, but app.yaml sets SECRET_SCOPE to a literal value`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := writeAuthModeProject(t, tt.appYAML, tt.bundle)
			err := ValidateAuthModes(dir, filepath.Join(dir, "databricks.yml"))
			if tt.wantErr == "" {
				assert.NoError(t, err)
				return
			}
			assert.EqualError(t, err, tt.wantErr)
		})
	}
}

func TestValidateAuthModesWithoutManifest(t *testing.T) {
	dir := t.TempDir()
	assert.NoError(t, ValidateAuthModes(dir, filepath.Join(dir, "databricks.yml")))
}

func TestValidateAuthModesFollowsIncludes(t *testing.T) {
	// An OBO resource whose user_api_scopes live in an included file must not be
	// flagged as missing its scope.
	dir := writeAuthModeProject(t, "env:\n  - name: WAREHOUSE_ID\n    value: wh1\n", "resources: {}\n")
	configDir := t.TempDir()
	configFile := filepath.Join(configDir, "custom.json")
	require.NoError(t, os.WriteFile(configFile, []byte(`{"include":["resources/*.yml"]}`), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(configDir, "resources"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(configDir, "resources", "app.yml"), []byte(fmt.Sprintf("resources:\n  apps:\n    app:\n      source_code_path: %q\n      user_api_scopes:\n        - sql\n", filepath.ToSlash(dir))), 0o644))

	assert.NoError(t, ValidateAuthModes(dir, configFile))
}

func TestValidateAuthModesExcludesConventionalRootAlias(t *testing.T) {
	dir := writeAuthModeProject(t, "env:\n  - name: WAREHOUSE_ID\n    value: wh1\n", "resources: {}\n")
	conventional := filepath.Join(dir, "databricks.json")
	require.NoError(t, os.WriteFile(conventional, []byte(`{"bundle":{"name":"sibling"},"resources":{"apps":{"app":{"user_api_scopes":["sql"]}}}}`), 0o600))
	alias := filepath.Join(dir, "Databricks.JSON")
	if _, err := os.Stat(alias); errors.Is(err, os.ErrNotExist) {
		require.NoError(t, os.Symlink(conventional, alias))
	}
	configFile := filepath.Join(dir, "custom.json")
	require.NoError(t, os.WriteFile(configFile, []byte(`{"include":["Databricks.JSON"]}`), 0o600))
	err := ValidateAuthModes(dir, configFile, "databricks.json")
	assert.ErrorContains(t, err, `scope "sql" is missing from user_api_scopes in custom.json`)
}

func TestValidateAuthModesSourceDirectoryAliases(t *testing.T) {
	parent := t.TempDir()
	dir := filepath.Join(parent, "Project")
	require.NoError(t, os.Mkdir(dir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "appkit.plugins.json"), []byte(authModeManifest), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "app.yaml"), []byte("env:\n  - name: WAREHOUSE_ID\n    value: wh1\n"), 0o600))
	configFile := filepath.Join(parent, "custom.json")
	for _, name := range []string{"case alias", "directory symlink"} {
		t.Run(name, func(t *testing.T) {
			alias := filepath.Join(parent, "linked-project")
			if name == "directory symlink" {
				if err := os.Symlink(dir, alias); err != nil {
					t.Skipf("cannot create directory symlink: %v", err)
				}
			} else {
				alias = filepath.Join(parent, strings.ToUpper(filepath.Base(dir)))
				if _, err := os.Stat(alias); err != nil {
					t.Skip("filesystem is case sensitive")
				}
			}
			content := fmt.Sprintf(`{"resources":{"apps":{"app":{"source_code_path":%q,"user_api_scopes":["sql"]}}}}`, filepath.ToSlash(alias))
			require.NoError(t, os.WriteFile(configFile, []byte(content), 0o600))
			assert.NoError(t, ValidateAuthModes(dir, configFile))
		})
	}
}
