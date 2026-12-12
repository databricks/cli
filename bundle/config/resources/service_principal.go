package resources

import (
	"context"
	"net/url"

	"github.com/databricks/cli/libs/log"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/marshal"
	"github.com/databricks/databricks-sdk-go/service/iam"
)

// ServicePrincipalConfig is the bundle-authored state for a workspace service principal.
// Its fields are the SCIM ServicePrincipalsV2 attributes in snake_case.
type ServicePrincipalConfig struct {
	// Identity-federated workspaces manage service principal names at the account level.
	// If a rename is not applied, restore the previous name or rename it at the account level.
	DisplayName string `json:"display_name"`

	// Application ID of an Entra ID principal on Azure. Omit it to let the backend generate
	// one. Changing it recreates the service principal. To run jobs as this principal in the
	// same deploy, declare CAN_USE for the deploying identity under permissions. Without the
	// block, job deployment can fail with 403 until the identity has the User role.
	ApplicationId string `json:"application_id,omitempty"`

	// Omit it to keep the backend default (active), which is the same as not managing it.
	Active *bool `json:"active,omitempty"`

	// In YAML, omit entitlements to leave them unmanaged, or set an empty list to clear them.
	// Python bundles treat `entitlements=[]` as omitted; use YAML to clear entitlements or create a
	// principal without default entitlements.
	Entitlements []ServicePrincipalEntitlement `json:"entitlements,omitzero"`
}

// ServicePrincipalEntitlement is one entitlement, such as "workspace-access" or "allow-cluster-create".
type ServicePrincipalEntitlement struct {
	Value string `json:"value"`
}

// ServicePrincipalPermissionLevel is a role on a service principal.
type ServicePrincipalPermissionLevel string

const (
	ServicePrincipalPermissionCanUse    ServicePrincipalPermissionLevel = "CAN_USE"
	ServicePrincipalPermissionCanManage ServicePrincipalPermissionLevel = "CAN_MANAGE"
)

func (ServicePrincipalPermissionLevel) Values() []ServicePrincipalPermissionLevel {
	return []ServicePrincipalPermissionLevel{ServicePrincipalPermissionCanUse, ServicePrincipalPermissionCanManage}
}

// ServicePrincipalPermission grants a role to one principal.
type ServicePrincipalPermission PermissionT[ServicePrincipalPermissionLevel]

// ServicePrincipal is a workspace service principal, managed through the workspace SCIM API.
// Groups and roles are not bundle fields: they are managed outside the bundle and kept on update.
type ServicePrincipal struct {
	BaseResource
	ID string `json:"id,omitempty" bundle:"readonly"`

	// Permissions grant account principals use or management access to this service principal.
	// CAN_MANAGE includes CAN_USE, and the deploying identity keeps CAN_MANAGE. Writing a rule set
	// needs the account ID (workspace.account_id, DATABRICKS_ACCOUNT_ID or the profile).
	// The deploying identity must already have the Manager role to update permissions. Grant it
	// before binding a principal or switching deployers to avoid 403 errors. Only account groups
	// are supported, and the User role may take a moment to propagate.
	Permissions []ServicePrincipalPermission `json:"permissions,omitempty"`

	ServicePrincipalConfig
}

func (s *ServicePrincipal) UnmarshalJSON(b []byte) error {
	return marshal.Unmarshal(b, s)
}

func (s ServicePrincipal) MarshalJSON() ([]byte, error) {
	return marshal.Marshal(s)
}

func (*ServicePrincipal) Exists(ctx context.Context, w *databricks.WorkspaceClient, id string) (bool, error) {
	_, err := w.ServicePrincipalsV2.Get(ctx, iam.GetServicePrincipalRequest{Id: id})
	if err != nil {
		if apierr.IsMissing(err) {
			log.Debugf(ctx, "service principal %s does not exist", id)
			return false, nil
		}
		return false, err
	}
	return true, nil
}

func (*ServicePrincipal) ResourceDescription() ResourceDescription {
	return ResourceDescription{
		SingularName:  "service_principal",
		PluralName:    "service_principals",
		SingularTitle: "Service Principal",
		PluralTitle:   "Service Principals",
	}
}

func (s *ServicePrincipal) GetName() string {
	return s.DisplayName
}

// No workspace page is addressed by the service principal ID, so there is no URL.
func (s *ServicePrincipal) GetURL() (string, bool) {
	return "", false
}

// InitializeURL leaves URL unset. See GetURL.
func (s *ServicePrincipal) InitializeURL(_ url.URL) {}
