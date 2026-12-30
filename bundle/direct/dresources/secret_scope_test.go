package dresources

import (
	"testing"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/structs/structaccess"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/databricks-sdk-go/service/workspace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// PrepareState moves name, backend_type and keyvault_metadata to other state paths, so
// PrepareInputConfig returns the references in them under paths that exist in the state.
func TestSecretScopePrepareInputConfig(t *testing.T) {
	tests := []struct {
		name  string
		input *resources.SecretScope
		refs  map[string]string
	}{
		{
			name: "references in every field",
			input: &resources.SecretScope{
				Name:        "${resources.jobs.foo.name}-scope",
				BackendType: "${resources.jobs.foo.description}",
				KeyvaultMetadata: &workspace.AzureKeyVaultSecretScopeMetadata{
					DnsName:    "https://${resources.jobs.foo.name}.vault.azure.net/",
					ResourceId: "${resources.jobs.foo.id}",
				},
			},
			refs: map[string]string{
				"scope":                              "${resources.jobs.foo.name}-scope",
				"scope_backend_type":                 "${resources.jobs.foo.description}",
				"backend_azure_keyvault.dns_name":    "https://${resources.jobs.foo.name}.vault.azure.net/",
				"backend_azure_keyvault.resource_id": "${resources.jobs.foo.id}",
			},
		},
		{
			name: "literals and escaped references",
			input: &resources.SecretScope{
				Name:        "$${resources.jobs.foo.name}",
				BackendType: workspace.ScopeBackendTypeAzureKeyvault,
				KeyvaultMetadata: &workspace.AzureKeyVaultSecretScopeMetadata{
					DnsName:    "https://my-vault.vault.azure.net/",
					ResourceId: "my-vault-id",
				},
			},
			refs: map[string]string{},
		},
		{
			name: "no keyvault metadata",
			input: &resources.SecretScope{
				Name: "${resources.jobs.foo.name}-scope",
			},
			refs: map[string]string{
				"scope": "${resources.jobs.foo.name}-scope",
			},
		},
	}

	adapter, err := NewAdapter(SupportedResources["secret_scopes"], "secret_scopes", nil)
	require.NoError(t, err)

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sv, err := adapter.PrepareInputConfig(tt.input, "resources.secret_scopes.foo")
			require.NoError(t, err)

			assert.Same(t, tt.input, sv.Value)
			assert.Equal(t, tt.refs, sv.Refs)
			for path := range sv.Refs {
				assert.NoError(t, structaccess.ValidatePath(adapter.StateType(), structpath.MustParsePath(path)), path)
			}
		})
	}
}
