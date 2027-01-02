package direct

import (
	"encoding/json"
	"testing"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/direct/dstate"
	"github.com/stretchr/testify/require"
)

func TestResolveServicePrincipalPermissions(t *testing.T) {
	ready := []resources.Permission{
		{UserName: "user@example.test", Level: "CAN_MANAGE"},
		{ServicePrincipalName: "existing-id", Level: "CAN_VIEW"},
		{ServicePrincipalName: "prefix-${resources.service_principals.sp1.application_id}", Level: "CAN_VIEW"},
	}
	deferred := []resources.Permission{
		{ServicePrincipalName: "${resources.service_principals.sp1.application_id}", Level: "CAN_VIEW"},
		{ServicePrincipalName: "${resources.service_principals.sp2.application_id}", Level: "CAN_MANAGE"},
	}
	all := append(append([]resources.Permission{}, ready...), deferred...)
	var deployment DeploymentBundle
	actualReady, actualDeferred := deployment.ResolveServicePrincipalPermissions(all)
	require.Equal(t, ready, actualReady)
	require.Equal(t, deferred, actualDeferred)

	data := dstate.Database{State: map[string]dstate.ResourceEntry{
		"resources.service_principals.sp1": {ID: "id1", State: json.RawMessage(`{"application_id":"app-id"}`)},
	}}
	deployment.StateDB.OpenWithData("state", data)
	want := append(append([]resources.Permission{}, ready...), resources.Permission{ServicePrincipalName: "app-id", Level: "CAN_VIEW"})
	actualReady, actualDeferred = deployment.ResolveServicePrincipalPermissions(all)
	require.Equal(t, want, actualReady)
	require.Equal(t, deferred[1:], actualDeferred)
	actualReady, actualDeferred = ResolveServicePrincipalPermissionsFromData(data, all)
	require.Equal(t, want, actualReady)
	require.Equal(t, deferred[1:], actualDeferred)
}

func TestResolveServicePrincipalPermissionsWithoutReferences(t *testing.T) {
	input := []resources.Permission{{UserName: "user@example.test", Level: "CAN_MANAGE"}}
	ready, deferred := ResolveServicePrincipalPermissionsFromData(dstate.Database{}, input)
	require.Equal(t, input, ready)
	require.Empty(t, deferred)
}

func TestResolveServicePrincipalPermissionsRequireState(t *testing.T) {
	input := []resources.Permission{{ServicePrincipalName: "${resources.service_principals.sp1.application_id}", Level: "CAN_VIEW"}}
	ready, deferred := ResolveServicePrincipalPermissionsFromData(dstate.Database{}, input)
	require.Empty(t, ready)
	require.Equal(t, input, deferred)
}

func TestValidateServicePrincipalPermissionReferences(t *testing.T) {
	cfg := &config.Root{
		Permissions: []resources.Permission{{ServicePrincipalName: "${resources.service_principals.typo.application_id}"}},
	}
	require.EqualError(t, ValidateServicePrincipalPermissionReferences(cfg), `permissions[0] references undefined service principal "typo"`)

	cfg.Resources.ServicePrincipals = map[string]*resources.ServicePrincipal{
		"typo": {},
	}
	require.NoError(t, ValidateServicePrincipalPermissionReferences(cfg))
}
