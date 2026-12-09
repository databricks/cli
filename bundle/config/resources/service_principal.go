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
	// one. Changing it recreates the service principal. The first deploy of a job that runs as
	// a principal defined in the same bundle fails with 403 until the deploying identity has
	// the Service Principal User role on it. Grant the role in the account console or through
	// the account access-control rule-set API, then deploy again.
	ApplicationId string `json:"application_id,omitempty"`

	// Omit it to keep the backend default (active), which is the same as not managing it.
	Active *bool `json:"active,omitempty"`

	// In YAML, omit entitlements to leave them unmanaged, or set an empty list to clear them.
	Entitlements []ServicePrincipalEntitlement `json:"entitlements,omitzero"`
}

// ServicePrincipalEntitlement is one entitlement, such as "workspace-access" or "allow-cluster-create".
type ServicePrincipalEntitlement struct {
	Value string `json:"value"`
}

// ServicePrincipal is a workspace service principal, managed through the workspace SCIM API.
// Groups and roles are not bundle fields: they are managed outside the bundle and kept on update.
type ServicePrincipal struct {
	BaseResource
	ID string `json:"id,omitempty" bundle:"readonly"`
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
