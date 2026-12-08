package auth

import (
	"testing"

	"github.com/databricks/databricks-sdk-go/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAuthTypeFromConfig(t *testing.T) {
	const host = "https://abc.cloud.databricks.test"
	cases := []struct {
		name     string
		keys     map[string]string
		authType string
	}{
		{
			name:     "explicit auth_type wins over inference",
			keys:     map[string]string{"host": host, "token": "dapi", "auth_type": "databricks-cli"},
			authType: "databricks-cli",
		},
		{
			name:     "explicit pat",
			keys:     map[string]string{"host": host, "token": "dapi", "auth_type": "pat"},
			authType: "pat",
		},
		{
			name:     "token implies pat",
			keys:     map[string]string{"host": host, "token": "dapi"},
			authType: "pat",
		},
		{
			name:     "username and password imply basic",
			keys:     map[string]string{"host": host, "username": "u", "password": "p"},
			authType: "basic",
		},
		{
			name: "conflicting pat and basic",
			keys: map[string]string{"host": host, "token": "dapi", "username": "u", "password": "p"},
		},
		{
			name: "token without host",
			keys: map[string]string{"token": "dapi"},
		},
		{
			name: "password without username",
			keys: map[string]string{"host": host, "password": "p"},
		},
		{
			name: "username without password",
			keys: map[string]string{"host": host, "username": "u"},
		},
		{
			name: "basic without host",
			keys: map[string]string{"username": "u", "password": "p"},
		},
		{
			name:     "client credentials imply oauth m2m",
			keys:     map[string]string{"host": host, "client_id": "c", "client_secret": "s"},
			authType: "oauth-m2m",
		},
		{
			name:     "explicit auth_type wins over client credentials",
			keys:     map[string]string{"host": host, "client_id": "c", "client_secret": "s", "auth_type": "azure-cli"},
			authType: "azure-cli",
		},
		{
			name: "conflicting pat and client credentials",
			keys: map[string]string{"host": host, "token": "dapi", "client_id": "c", "client_secret": "s"},
		},
		{
			name: "conflicting basic and client credentials",
			keys: map[string]string{"host": host, "username": "u", "password": "p", "client_id": "c", "client_secret": "s"},
		},
		{
			name:     "explicit auth type selects conflicting credentials",
			keys:     map[string]string{"host": host, "token": "dapi", "username": "u", "password": "p", "auth_type": "basic"},
			authType: "basic",
		},
		{
			name: "client id without secret",
			keys: map[string]string{"host": host, "client_id": "c"},
		},
		{
			name: "client secret without id",
			keys: map[string]string{"host": host, "client_secret": "s"},
		},
		{
			name: "client credentials without host",
			keys: map[string]string{"client_id": "c", "client_secret": "s"},
		},
		{
			name: "host only",
			keys: map[string]string{"host": host},
		},
		{
			name:     "azure client secret",
			keys:     map[string]string{"host": host, "cloud": "Azure", "azure_client_id": "c", "azure_client_secret": "s", "azure_tenant_id": "t"},
			authType: "azure-client-secret",
		},
		{
			name: "azure client secret without tenant",
			keys: map[string]string{"host": host, "cloud": "Azure", "azure_client_id": "c", "azure_client_secret": "s"},
		},
		{
			name: "azure client secret without secret",
			keys: map[string]string{"host": host, "cloud": "Azure", "azure_client_id": "c", "azure_tenant_id": "t"},
		},
		{
			name: "azure client secret on another cloud",
			keys: map[string]string{"host": host, "cloud": "GCP", "azure_client_id": "c", "azure_client_secret": "s", "azure_tenant_id": "t"},
		},
		{
			name:     "azure msi before client secret",
			keys:     map[string]string{"host": host, "cloud": "Azure", "azure_use_msi": "true", "azure_client_id": "c", "azure_client_secret": "s", "azure_tenant_id": "t"},
			authType: "azure-msi",
		},
		{
			name:     "azure msi with resource id",
			keys:     map[string]string{"azure_workspace_resource_id": "/subscriptions/test/resourceGroups/test/providers/Microsoft.Databricks/workspaces/test", "azure_use_msi": "true"},
			authType: "azure-msi",
		},
		{
			name: "azure msi without host or resource id",
			keys: map[string]string{"cloud": "Azure", "azure_use_msi": "true"},
		},
		{
			name: "azure cli needs runtime credentials",
			keys: map[string]string{"host": host, "cloud": "Azure", "azure_tenant_id": "t"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &config.Config{}
			require.NoError(t, config.ConfigAttributes.ResolveFromStringMap(cfg, tc.keys))
			assert.Equal(t, tc.authType, authTypeFromConfig(cfg))
		})
	}
}

func TestProfilesSkipValidateFlagIsAcceptedAndHidden(t *testing.T) {
	cmd := newProfilesCommand()
	flag := cmd.Flags().Lookup("skip-validate")
	require.NotNil(t, flag, "--skip-validate must still be accepted")
	assert.True(t, flag.Hidden, "--skip-validate should be hidden")
	require.NoError(t, cmd.Flags().Parse([]string{"--skip-validate"}))
}
