package iamutil

import (
	"uuid"

	"github.com/databricks/databricks-sdk-go/service/iam"
)

// Determines whether a given user is a service principal.
// This function uses a heuristic: if the user name is a UUID, then we assume
// it's a service principal. Unfortunately, the service principal listing API is too
// slow for our purposes. And the "users" and "service principals get" APIs
// only allow access by workspace admins.
func IsServicePrincipal(user *iam.User) bool {
	return IsServicePrincipalName(user.UserName)
}

func IsServicePrincipalName(userName string) bool {
	_, err := uuid.Parse(userName)
	return err == nil
}

// NormalizePrincipal moves a UUID user_name to service_principal_name when the latter is empty,
// matching how the permissions API returns service principal grants.
func NormalizePrincipal(userName, servicePrincipalName string) (string, string) {
	if servicePrincipalName == "" && IsServicePrincipalName(userName) {
		return "", userName
	}
	return userName, servicePrincipalName
}
