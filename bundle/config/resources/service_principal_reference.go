package resources

import (
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/dynvar"
)

// ServicePrincipalApplicationIDReference identifies a bundle principal's application ID reference.
func ServicePrincipalApplicationIDReference(value string) (dyn.Path, bool) {
	path, ok := dynvar.PureReferenceToPath(value)
	return path, ok && len(path) == 4 && path[0].Key() == "resources" && path[1].Key() == "service_principals" && path[3].Key() == "application_id"
}

// UndefinedServicePrincipalReference returns the key of the service principal that an application_id
// reference names and whether the bundle leaves it undefined. Validate and deploy share it so both
// reject the same references.
func UndefinedServicePrincipalReference(servicePrincipals map[string]*ServicePrincipal, value string) (string, bool) {
	path, ok := ServicePrincipalApplicationIDReference(value)
	if !ok {
		return "", false
	}
	key := path[2].Key()
	return key, servicePrincipals[key] == nil
}
