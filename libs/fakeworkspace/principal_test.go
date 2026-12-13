package fakeworkspace

import (
	"testing"

	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResolveIdentityServicePrincipalFromProfile(t *testing.T) {
	const appID = "11111111-2222-4333-8444-555555555555"
	cases := []struct {
		name    string
		profile string
		want    string
	}{
		{"pat", "token = dapi-secret", ""},
		{"databricks-cli", "auth_type = databricks-cli", ""},
		{"databricks-cli with a client id", "auth_type = databricks-cli\nclient_id = " + appID, ""},
		{"oauth-m2m", "client_id = " + appID + "\nclient_secret = secret", appID},
		{"oauth-m2m by auth type", "auth_type = oauth-m2m\nclient_id = " + appID + "\nclient_secret = secret", appID},
		{"oauth-m2m without a secret", "client_id = " + appID, ""},
		{"azure-client-secret", "auth_type = azure-client-secret\ncloud = Azure\nazure_client_id = " + appID + "\nazure_client_secret = secret\nazure_tenant_id = tenant", appID},
		{"azure-client-secret without a tenant", "auth_type = azure-client-secret\ncloud = Azure\nazure_client_id = " + appID + "\nazure_client_secret = secret", ""},
		{"azure-client-secret off Azure", "auth_type = azure-client-secret\nazure_client_id = " + appID + "\nazure_client_secret = secret\nazure_tenant_id = tenant", ""},
		{"azure-msi", "auth_type = azure-msi\ncloud = Azure\nazure_use_msi = true\nazure_client_id = " + appID, appID},
		{"azure-msi without azure_use_msi", "auth_type = azure-msi\ncloud = Azure\nazure_client_id = " + appID + "\nazure_client_secret = secret\nazure_tenant_id = tenant", ""},
		// Without an auth type, a cached login, which fake mode does not read, would come first.
		{"azure client secret without an auth type", "cloud = Azure\nazure_client_id = " + appID + "\nazure_client_secret = secret\nazure_tenant_id = tenant", ""},
		{"azure-cli", "auth_type = azure-cli\nazure_tenant_id = tenant", ""},
		{"file-oidc with a client id", "auth_type = file-oidc\nclient_id = " + appID, appID},
		{"file-oidc account wide", "auth_type = file-oidc", ""},
		{"basic", "username = someone\npassword = secret", ""},
		{"host only", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newSentinel(t)
			writeConfigFile(t, "[p]\nhost = "+s.server.URL+"\n"+tc.profile+"\n")

			id, err := ResolveIdentity(t.Context(), &config.Config{Profile: "p"})
			require.NoError(t, err)
			assert.Equal(t, tc.want, id.ServicePrincipal)
			s.assertUntouched(t)
		})
	}
}

func TestResolveIdentityServicePrincipalFromEnvironment(t *testing.T) {
	const appID = "11111111-2222-4333-8444-555555555555"
	cases := map[string]struct {
		vars map[string]string
		want string
	}{
		"pat":                 {map[string]string{"DATABRICKS_TOKEN": "dapi-secret"}, ""},
		"oauth-m2m":           {map[string]string{"DATABRICKS_CLIENT_ID": appID, "DATABRICKS_CLIENT_SECRET": "secret"}, appID},
		"azure-client-secret": {map[string]string{"DATABRICKS_AUTH_TYPE": "azure-client-secret", "DATABRICKS_CLOUD": "Azure", "ARM_CLIENT_ID": appID, "ARM_CLIENT_SECRET": "secret", "ARM_TENANT_ID": "tenant"}, appID},
		"databricks-cli":      {map[string]string{"DATABRICKS_AUTH_TYPE": "databricks-cli"}, ""},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			s := newSentinel(t)
			t.Setenv("DATABRICKS_HOST", s.server.URL)
			for k, v := range tc.vars {
				t.Setenv(k, v)
			}

			id, err := ResolveIdentity(t.Context(), &config.Config{})
			require.NoError(t, err)
			assert.Equal(t, tc.want, id.ServicePrincipal)
			s.assertUntouched(t)
		})
	}
}

func TestSetSessionUser(t *testing.T) {
	const appID = "11111111-2222-4333-8444-555555555555"

	w := testserver.NewFakeWorkspace("http://example.test", "token")
	setSessionUser(w, Identity{})
	assert.Equal(t, testserver.TestUser.UserName, w.CurrentUser().UserName)

	setSessionUser(w, Identity{ServicePrincipal: appID})
	assert.Equal(t, appID, w.CurrentUser().UserName)
	assert.Equal(t, appID, w.MeUser("token").UserName)

	// The user a seed set is the deployer's, and wins.
	w.SetCurrentUser(testserver.TestUser)
	assert.Equal(t, testserver.TestUser.UserName, w.CurrentUser().UserName)
}
