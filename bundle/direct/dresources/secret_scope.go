package dresources

import (
	"context"
	"maps"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/dyn/dynvar"
	"github.com/databricks/cli/libs/structs/structvar"
	"github.com/databricks/cli/libs/utils"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/marshal"
	"github.com/databricks/databricks-sdk-go/service/workspace"
)

type ResourceSecretScope struct {
	client *databricks.WorkspaceClient
}

type SecretScopeConfig struct {
	workspace.CreateScope
}

// SecretScopeRemote is remote state for a secret scope. The Secrets API returns scopes as
// workspace.SecretScope (name/backend_type/keyvault_metadata); DoRead maps those onto the field
// names the state uses (scope/scope_backend_type/backend_azure_keyvault) so RemapState is a plain
// field copy. name is retained because `${resources.secret_scopes.<key>.name}` references resolve
// against the remote type.
type SecretScopeRemote struct {
	Name                 string                                      `json:"name"`
	Scope                string                                      `json:"scope"`
	ScopeBackendType     workspace.ScopeBackendType                  `json:"scope_backend_type,omitempty"`
	BackendAzureKeyvault *workspace.AzureKeyVaultSecretScopeMetadata `json:"backend_azure_keyvault,omitempty"`
	ForceSendFields      []string                                    `json:"-"`
}

// Custom marshalers so the root ForceSendFields is honored: a force-sent zero-valued
// scalar (e.g. scope_backend_type) survives serialization instead of being dropped by
// omitempty, which plain encoding/json would do since it does not know the convention.
func (s *SecretScopeRemote) UnmarshalJSON(b []byte) error {
	return marshal.Unmarshal(b, s)
}

func (s SecretScopeRemote) MarshalJSON() ([]byte, error) {
	return marshal.Marshal(s)
}

func (*ResourceSecretScope) New(client *databricks.WorkspaceClient) *ResourceSecretScope {
	return &ResourceSecretScope{
		client: client,
	}
}

// PrepareInputConfig returns the references in name, backend_type and keyvault_metadata under the
// state fields PrepareState copies them to. The planner finds references in the config only under
// the same path in the state, so without them a reference would be deployed as text.
func (*ResourceSecretScope) PrepareInputConfig(input *resources.SecretScope, _ string) (*structvar.StructVar, error) {
	refs := map[string]string{
		"scope":              input.Name,
		"scope_backend_type": string(input.BackendType),
	}
	if input.KeyvaultMetadata != nil {
		refs["backend_azure_keyvault.dns_name"] = input.KeyvaultMetadata.DnsName
		refs["backend_azure_keyvault.resource_id"] = input.KeyvaultMetadata.ResourceId
	}
	maps.DeleteFunc(refs, func(_, value string) bool {
		return !dynvar.ContainsVariableReference(value)
	})
	return &structvar.StructVar{Value: input, Refs: refs}, nil
}

func (*ResourceSecretScope) PrepareState(input *resources.SecretScope) *SecretScopeConfig {
	return &SecretScopeConfig{
		Scope:                  input.Name,
		ScopeBackendType:       input.BackendType,
		BackendAzureKeyvault:   input.KeyvaultMetadata,
		InitialManagePrincipal: "",
		ForceSendFields:        nil,
	}
}

func (*ResourceSecretScope) RemapState(remote *SecretScopeRemote) *SecretScopeConfig {
	return &SecretScopeConfig{
		Scope:                  remote.Scope,
		ScopeBackendType:       remote.ScopeBackendType,
		BackendAzureKeyvault:   remote.BackendAzureKeyvault,
		InitialManagePrincipal: "",
		ForceSendFields:        utils.FilterFields[workspace.CreateScope](remote.ForceSendFields),
	}
}

// DoRead fetches the secret scope by name. Since the Secrets API does not provide
// a "get by name" endpoint (see https://docs.databricks.com/api/workspace/secrets),
// we must list all scopes and filter by name to check if the scope still exists.
func (r *ResourceSecretScope) DoRead(ctx context.Context, id string) (*SecretScopeRemote, error) {
	scopes, err := r.client.Secrets.ListScopesAll(ctx)
	if err != nil {
		return nil, err
	}

	for _, scope := range scopes {
		if scope.Name == id {
			return &SecretScopeRemote{
				Name:                 scope.Name,
				Scope:                scope.Name,
				ScopeBackendType:     scope.BackendType,
				BackendAzureKeyvault: scope.KeyvaultMetadata,
				ForceSendFields:      nil,
			}, nil
		}
	}

	return nil, apierr.ErrNotFound
}

func (r *ResourceSecretScope) DoCreate(ctx context.Context, state *SecretScopeConfig) (string, *SecretScopeRemote, error) {
	err := r.client.Secrets.CreateScope(ctx, state.CreateScope)
	if err != nil {
		return "", nil, err
	}

	return state.Scope, nil, nil
}

// DoUpdate is not intentionally implemented here because scopes do not support a update API. All fields are marked to
// return a recreate trigger.

func (r *ResourceSecretScope) DoDelete(ctx context.Context, id string, _ *SecretScopeConfig) error {
	return r.client.Secrets.DeleteScopeByScope(ctx, id)
}
