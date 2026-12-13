package fakeworkspace

import (
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/service/iam"
)

// setSessionUser makes the fake answer as the service principal the command authenticates
// as. Without one it answers as its standard user. A user the fake was seeded with takes
// precedence: the deployment it stands in for was made by that user.
func setSessionUser(w *testserver.FakeWorkspace, id Identity) {
	if id.ServicePrincipal == "" {
		return
	}
	w.SetSessionUser(iam.User{Id: testserver.UserID, UserName: id.ServicePrincipal})
}

// servicePrincipalOf returns the application ID of the service principal a resolved cfg
// authenticates as, or "" for a user or when the configuration does not say. A user's name
// is known only to the workspace, which fake workspace mode does not ask; a service
// principal's name is its application ID, the client ID the configuration carries.
//
// It reads the secrets only to tell which credential the SDK would use, so it is called
// before they are dropped. The client ID it returns is not a secret.
//
// Each case asks for what the SDK's strategy of that name needs before it applies. Without
// an auth type, the CLI tries a token, a user name and password, then OAuth M2M, and only
// after those a cached login (libs/auth/credentials.go), which fake workspace mode does not
// read. So only M2M can be told apart then; a federated or Azure principal needs its auth
// type set, and is otherwise taken for a user.
func servicePrincipalOf(cfg *config.Config) string {
	m2m := cfg.ClientID != "" && cfg.ClientSecret != ""
	switch cfg.AuthType {
	case "":
		if cfg.Token != "" || (cfg.Username != "" && cfg.Password != "") || !m2m {
			return ""
		}
		return cfg.ClientID
	case "oauth-m2m":
		if m2m {
			return cfg.ClientID
		}
	case "github-oidc", "azure-devops-oidc", "env-oidc", "file-oidc":
		// With a client ID the token is exchanged for that service principal's; without one
		// the federation policy is account wide and names nobody here.
		return cfg.ClientID
	case "azure-client-secret":
		if cfg.AzureClientID != "" && cfg.AzureClientSecret != "" && cfg.AzureTenantID != "" && cfg.IsAzure() {
			return cfg.AzureClientID
		}
	case "azure-msi":
		// A managed identity without a client ID is the system-assigned one, whose
		// application ID only Azure knows.
		if cfg.AzureClientID != "" && cfg.AzureUseMSI && cfg.IsAzure() {
			return cfg.AzureClientID
		}
	}
	return ""
}
