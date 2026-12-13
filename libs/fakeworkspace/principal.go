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
func servicePrincipalOf(cfg *config.Config) string {
	switch cfg.AuthType {
	case "":
		// The SDK tries a token before any client credential.
		if cfg.Token != "" {
			return ""
		}
	case "oauth-m2m", "azure-client-secret", "azure-msi":
	default:
		return ""
	}
	if cfg.ClientID != "" && cfg.ClientSecret != "" && (cfg.AuthType == "" || cfg.AuthType == "oauth-m2m") {
		return cfg.ClientID
	}
	if cfg.AzureClientID != "" && (cfg.AzureClientSecret != "" || cfg.AzureUseMSI) && cfg.AuthType != "oauth-m2m" {
		return cfg.AzureClientID
	}
	return ""
}
