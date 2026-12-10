package validate

import (
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/diag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPolicies(t *testing.T) {
	tests := []struct {
		name      string
		yaml      string
		wantPath  string
		wantError string
	}{
		{
			name: "service policy",
			yaml: `
resources:
  policies:
    foo:
      name: my_policy
      on_securable_type: SCHEMA
      on_securable_fullname: main.default
      policy_type: POLICY_TYPE_SERVICE
`,
		},
		{
			name: "policy type given as a reference",
			yaml: `
resources:
  policies:
    foo:
      name: my_policy
      on_securable_type: SCHEMA
      on_securable_fullname: main.default
      policy_type: ${var.policy_type}
`,
		},
		{
			name: "policy type missing",
			yaml: `
resources:
  policies:
    foo:
      name: my_policy
      on_securable_type: SCHEMA
      on_securable_fullname: main.default
`,
		},
		{
			name: "row filter policy",
			yaml: `
resources:
  policies:
    foo:
      name: my_policy
      on_securable_type: SCHEMA
      on_securable_fullname: main.default
      policy_type: POLICY_TYPE_ROW_FILTER
`,
			wantPath:  "resources.policies.foo.policy_type",
			wantError: "policies.foo: policy_type POLICY_TYPE_ROW_FILTER is not supported; bundles support only service policies (POLICY_TYPE_SERVICE) for now",
		},
		{
			name: "name missing",
			yaml: `
resources:
  policies:
    foo:
      on_securable_type: SCHEMA
      on_securable_fullname: main.default
      policy_type: POLICY_TYPE_SERVICE
`,
			wantPath:  "resources.policies.foo",
			wantError: "policies.foo: name is required",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root, diags := config.LoadFromBytes("databricks.yml", []byte(tc.yaml))
			require.Empty(t, diags)
			b := &bundle.Bundle{Config: *root}

			diags = Policies().Apply(t.Context(), b)
			if tc.wantError == "" {
				assert.Empty(t, diags)
				return
			}
			require.Len(t, diags, 1)
			assert.Equal(t, diag.Error, diags[0].Severity)
			assert.Equal(t, tc.wantError, diags[0].Summary)
			assert.Equal(t, tc.wantPath, diags[0].Paths[0].String())
			require.Len(t, diags[0].Locations, 1)
			assert.Equal(t, "databricks.yml", diags[0].Locations[0].File)
		})
	}
}
