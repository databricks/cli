package rules

import (
	"fmt"

	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structvar"
)

// The SDK reads these fields to authenticate before the bundle's variables are resolved. A field
// that is not a string (azure_use_msi) keeps a reference written there apart; @raw reads it.
//
//spec:check workspace.{host, profile, auth_type, metadata_service_url, client_id, google_service_account, azure_use_msi, azure_client_id, azure_tenant_id, azure_environment, azure_login_app_id, account_id, workspace_id}
//spec:arg raw value@raw
func noInterpolationInAuthField(raw string, path *structpath.PathNode) diag.Diagnostics {
	if !structvar.ContainsVariableReference(raw) {
		return nil
	}
	name, _ := path.StringKey()
	envVar, ok := auth.GetEnvFor(name)
	if !ok {
		return nil
	}
	return diag.Diagnostics{{
		Severity: diag.Warning,
		Summary:  "Variable interpolation is not supported for fields that configure authentication",
		Detail: fmt.Sprintf(`Interpolation is not supported for the field %s. Please set
the %s environment variable if you wish to configure this field at runtime.`, path.String(), envVar),
	}}
}

//spec:check bundle.name
func noInterpolationInBundleName(value string) diag.Diagnostics {
	if !structvar.ContainsVariableReference(value) {
		return nil
	}
	return diag.Diagnostics{{
		Severity: diag.Warning,
		Summary: `Please do not use variable interpolation in the name of your bundle. The name of your bundle
is a part of the path at which your bundle state is stored at by default. Parameterizing it at
runtime can have unexpected consequences like duplicate deployments or resources not being
cleaned up during bundle destroy.`,
	}}
}
