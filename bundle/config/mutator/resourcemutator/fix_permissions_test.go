package resourcemutator

import (
	"bytes"
	"testing"

	"github.com/databricks/databricks-sdk-go/service/jobs"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/yamlloader"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetLevelScore(t *testing.T) {
	assert.Equal(t, 17, resources.GetLevelScore("CAN_MANAGE"))
	assert.Equal(t, 0, resources.GetLevelScore("UNKNOWN_PERMISSION"))
	assert.Equal(t, resources.GetLevelScore("CAN_MANAGE"), resources.GetLevelScore("CAN_MANAGE_SOMETHING_ELSE"))
	assert.Equal(t, resources.GetLevelScore("CAN_MANAGE_RUN"), resources.GetLevelScore("CAN_MANAGE_RUN1"))
}

func TestGetMaxLevel(t *testing.T) {
	assert.Equal(t, "IS_OWNER", resources.GetMaxLevel("IS_OWNER", "CAN_MANAGE"))
	assert.Equal(t, "IS_OWNER", resources.GetMaxLevel("CAN_MANAGE", "IS_OWNER"))
	assert.Equal(t, "CAN_MANAGE", resources.GetMaxLevel("CAN_MANAGE", "CAN_EDIT"))
	assert.Equal(t, "CAN_EDIT", resources.GetMaxLevel("CAN_READ", "CAN_EDIT"))

	assert.Equal(t, "CAN_MANAGE", resources.GetMaxLevel("CAN_MANAGE", "CAN_MANAGE"))
	assert.Equal(t, "CAN_READ", resources.GetMaxLevel("CAN_READ", ""))
	assert.Equal(t, "CAN_READ", resources.GetMaxLevel("", "CAN_READ"))
	assert.Empty(t, resources.GetMaxLevel("", ""))

	assert.Equal(t, "UNKNOWN_B", resources.GetMaxLevel("UNKNOWN_A", "UNKNOWN_B"))
	assert.Equal(t, "UNKNOWN_B", resources.GetMaxLevel("UNKNOWN_B", "UNKNOWN_A"))
}

func TestUseMaximumLevelKeepsDeclaredEntries(t *testing.T) {
	viewerLoc := []diag.Location{{File: "databricks.yml", Line: 10}}
	managerLoc := []diag.Location{{File: "databricks.yml", Line: 14}}
	viewer := dyn.NewValue(map[string]dyn.Value{"level": dyn.V("CAN_VIEW"), "user_name": dyn.V("viewer@example.com")}, viewerLoc)
	lower := dyn.NewValue(map[string]dyn.Value{"level": dyn.V("CAN_VIEW"), "group_name": dyn.V("users")}, viewerLoc)
	higher := dyn.NewValue(map[string]dyn.Value{"level": dyn.V("CAN_MANAGE"), "group_name": dyn.V("users")}, managerLoc)

	result, err := useMaximumLevel(dyn.V([]dyn.Value{viewer, lower, higher}), "jobs", func(s string) string { return s })
	require.NoError(t, err)

	permissions := result.MustSequence()
	require.Len(t, permissions, 2)
	assert.Equal(t, viewerLoc, permissions[0].Locations())
	assert.Equal(t, managerLoc, permissions[1].Locations())
	assert.Equal(t, "CAN_MANAGE", permissions[1].Get("level").MustString())
}

func TestUseMaximumLevelMergesServicePrincipalUserName(t *testing.T) {
	const principal = "aaaaaaaa-bbbb-4ccc-dddd-eeeeeeeeeeee"
	tests := []struct {
		name, firstKey, secondKey string
		tie                       bool
	}{
		{
			name:      "service principal has higher level",
			firstKey:  "user_name",
			secondKey: "service_principal_name",
		},
		{
			name:      "user name has higher level",
			firstKey:  "service_principal_name",
			secondKey: "user_name",
		},
		{
			name:      "first declaration wins a tie",
			firstKey:  "user_name",
			secondKey: "service_principal_name",
			tie:       true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			firstLevel := "CAN_VIEW"
			if tc.tie {
				firstLevel = "CAN_MANAGE"
			}
			firstLoc := []diag.Location{{File: "first.yml", Line: 1}}
			secondLoc := []diag.Location{{File: "second.yml", Line: 2}}
			first := dyn.NewValue(map[string]dyn.Value{"level": dyn.V(firstLevel), tc.firstKey: dyn.V(principal)}, firstLoc)
			second := dyn.NewValue(map[string]dyn.Value{"level": dyn.V("CAN_MANAGE"), tc.secondKey: dyn.V(principal)}, secondLoc)
			result, err := useMaximumLevel(dyn.V([]dyn.Value{first, second}), "jobs", func(s string) string { return s })
			require.NoError(t, err)
			permissions := result.MustSequence()
			require.Len(t, permissions, 1)
			assert.Equal(t, "CAN_MANAGE", permissions[0].Get("level").MustString())
			if tc.tie {
				assert.Equal(t, principal, permissions[0].Get(tc.firstKey).MustString())
				assert.Equal(t, firstLoc, permissions[0].Locations())
			} else {
				assert.Equal(t, principal, permissions[0].Get(tc.secondKey).MustString())
				assert.Equal(t, secondLoc, permissions[0].Locations())
			}
		})
	}
}

func TestServicePrincipalEmptyPermissionsInConfig(t *testing.T) {
	root, err := yamlloader.LoadYAML("test", bytes.NewBufferString(`
workspace:
  current_user:
    userName: user@example.test
resources:
  service_principals:
    empty:
      display_name: empty
      permissions: []
    absent:
      display_name: absent
`))
	require.NoError(t, err)
	b := &bundle.Bundle{}
	require.NoError(t, b.Config.Mutate(func(dyn.Value) (dyn.Value, error) { return root, nil }))
	diags := FixPermissions().Apply(t.Context(), b)
	require.NoError(t, diags.Error())
	require.Len(t, b.Config.Resources.ServicePrincipals["empty"].Permissions, 1)
	assert.Equal(t, resources.ServicePrincipalPermissionCanManage, b.Config.Resources.ServicePrincipals["empty"].Permissions[0].Level)
	assert.Empty(t, b.Config.Resources.ServicePrincipals["absent"].Permissions)
}

func TestFixPermissionsMergesDeployerReference(t *testing.T) {
	// The deployer is a bundle principal and an entry names it through a reference to the
	// principal's application ID, which resolves to the deployer. The grant counts as the
	// deployer's, so no second, literal grant is added for it.
	root, err := yamlloader.LoadYAML("test", bytes.NewBufferString(`
workspace:
  current_user:
    userName: aaaaaaaa-bbbb-4ccc-dddd-eeeeeeeeeeee
resources:
  service_principals:
    sp1:
      display_name: sp1
      application_id: aaaaaaaa-bbbb-4ccc-dddd-eeeeeeeeeeee
  jobs:
    job1:
      name: job1
      permissions:
        - level: CAN_MANAGE
          service_principal_name: ${resources.service_principals.sp1.application_id}
`))
	require.NoError(t, err)
	b := &bundle.Bundle{}
	require.NoError(t, b.Config.Mutate(func(dyn.Value) (dyn.Value, error) { return root, nil }))
	diags := FixPermissions().Apply(t.Context(), b)
	require.NoError(t, diags.Error())
	permissions := b.Config.Resources.Jobs["job1"].Permissions
	require.Len(t, permissions, 1)
	assert.Equal(t, jobs.JobPermissionLevel("IS_OWNER"), permissions[0].Level)
	assert.Equal(t, "${resources.service_principals.sp1.application_id}", permissions[0].ServicePrincipalName)
}
