package resourcemutator

import (
	"bytes"
	"testing"

	"github.com/databricks/databricks-sdk-go/service/jobs"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/yamlloader"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetLevelScore(t *testing.T) {
	assert.Equal(t, 18, resources.GetLevelScore("CAN_MANAGE"))
	assert.Less(t, resources.GetLevelScore("CAN_VIEW"), resources.GetLevelScore("CAN_MANAGE_INSIGHTS"))
	assert.Less(t, resources.GetLevelScore("CAN_MANAGE_INSIGHTS"), resources.GetLevelScore("CAN_MANAGE"))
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

func TestFixPermissionsZeroOpsAgentKeepsDeployerAccess(t *testing.T) {
	const user = "deployer@example.com"
	path := dyn.NewPath(dyn.Key("resources"), dyn.Key("zero_ops_agents"), dyn.Key("agent"), dyn.Key("permissions"))
	permissions := dyn.V([]dyn.Value{
		dyn.V(map[string]dyn.Value{"level": dyn.V("CAN_MANAGE_INSIGHTS"), "user_name": dyn.V(user)}),
	})

	var diags diag.Diagnostics
	result, err := processPermissions(user, &diags)(path, permissions)
	require.NoError(t, err)
	require.Empty(t, diags)
	assert.Equal(t, []any{map[string]any{"level": "CAN_MANAGE", "user_name": user}}, result.AsAny())
}

func TestUseMaximumLevelKeepsDeclaredEntries(t *testing.T) {
	viewerLoc := []diag.Location{{File: "databricks.yml", Line: 10}}
	managerLoc := []diag.Location{{File: "databricks.yml", Line: 14}}
	viewer := dyn.NewValue(map[string]dyn.Value{"level": dyn.V("CAN_VIEW"), "user_name": dyn.V("viewer@example.com")}, viewerLoc)
	lower := dyn.NewValue(map[string]dyn.Value{"level": dyn.V("CAN_VIEW"), "group_name": dyn.V("users")}, viewerLoc)
	higher := dyn.NewValue(map[string]dyn.Value{"level": dyn.V("CAN_MANAGE"), "group_name": dyn.V("users")}, managerLoc)

	result, diags := useMaximumLevel(dyn.NewPath(), dyn.V([]dyn.Value{viewer, lower, higher}))
	require.Empty(t, diags)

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
			result, diags := useMaximumLevel(dyn.NewPath(), dyn.V([]dyn.Value{first, second}))
			require.Empty(t, diags)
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

func TestUseMaximumLevelWarningsWithServicePrincipals(t *testing.T) {
	const principal = "aaaaaaaa-bbbb-4ccc-dddd-eeeeeeeeeeee"
	const ref = "${resources.service_principals.sp.application_id}"
	entry := func(line int, fields map[string]dyn.Value) dyn.Value {
		return dyn.NewValue(fields, []diag.Location{{File: "bundle.yml", Line: line}})
	}
	permissions := dyn.V([]dyn.Value{
		entry(1, map[string]dyn.Value{"level": dyn.V("CAN_VIEW"), "service_principal_name": dyn.V(ref)}),
		entry(2, map[string]dyn.Value{"level": dyn.V("CAN_VIEW"), "user_name": dyn.V(principal)}),
		entry(3, map[string]dyn.Value{"level": dyn.V("CAN_MANAGE"), "service_principal_name": dyn.V(principal)}),
		dyn.NewValue("${resources.jobs.other.permissions[0]}", []diag.Location{{File: "bundle.yml", Line: 4}}),
		entry(5, map[string]dyn.Value{"user_name": dyn.V("alice@example.test")}),
		entry(6, map[string]dyn.Value{"level": dyn.V("CAN_VIEW")}),
		entry(7, map[string]dyn.Value{"level": dyn.V("CAN_VIEW"), "user_name": dyn.V("bob@example.test"), "group_name": dyn.V("team")}),
		createPermission("deployer@example.test", "IS_OWNER"),
	})
	path := dyn.NewPath(dyn.Key("resources"), dyn.Key("jobs"), dyn.Key("job"), dyn.Key("permissions"))
	result, diags := useMaximumLevel(path, permissions)

	entries := result.MustSequence()
	require.Len(t, entries, 4)
	assert.Equal(t, ref, entries[0].Get("service_principal_name").MustString())
	assert.Equal(t, principal, entries[1].Get("service_principal_name").MustString())
	assert.Equal(t, "CAN_MANAGE", entries[1].Get("level").MustString())
	assert.Equal(t, []diag.Location{{File: "bundle.yml", Line: 3}}, entries[1].Locations())
	assert.Equal(t, "bob@example.test", entries[2].Get("user_name").MustString())
	assert.False(t, entries[2].Get("group_name").IsValid())
	assert.Equal(t, "deployer@example.test", entries[3].Get("user_name").MustString())

	require.Len(t, diags, 4)
	for i, expected := range []struct {
		index   int
		summary string
	}{
		{
			index:   3,
			summary: referenceSummary,
		},
		{
			index:   4,
			summary: noLevelSummary,
		},
		{
			index:   5,
			summary: noPrincipalSummary,
		},
		{
			index:   6,
			summary: severalPrincipalsSummary,
		},
	} {
		assert.Equal(t, diag.Warning, diags[i].Severity)
		assert.Equal(t, expected.summary, diags[i].Summary)
		assert.Equal(t, []diag.Location{{File: "bundle.yml", Line: expected.index + 1}}, diags[i].Locations)
		assert.Equal(t, structpath.NewPathSlice("resources", "jobs", "job", "permissions", expected.index), diags[i].Paths)
	}
	assert.Contains(t, diags[3].Detail, "Only user_name is used; group_name ignored")
}

func TestWarnIgnoredBundlePermissionsAllowsServicePrincipalReference(t *testing.T) {
	b := &bundle.Bundle{Config: config.Root{Permissions: []resources.Permission{{
		Level:                "CAN_MANAGE",
		ServicePrincipalName: "${resources.service_principals.sp.application_id}",
	}}}}
	require.Empty(t, WarnIgnoredBundlePermissions().Apply(t.Context(), b))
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

func TestFixPermissionsPreservesDeployerReference(t *testing.T) {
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
	require.Empty(t, diags)
	permissions := b.Config.Resources.Jobs["job1"].Permissions
	require.NotEmpty(t, permissions)
	assert.Equal(t, jobs.JobPermissionLevel("CAN_MANAGE"), permissions[0].Level)
	assert.Equal(t, "${resources.service_principals.sp1.application_id}", permissions[0].ServicePrincipalName)
}
