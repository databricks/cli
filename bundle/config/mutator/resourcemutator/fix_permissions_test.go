package resourcemutator

import (
	"maps"
	"slices"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/databricks-sdk-go/service/iam"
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
	result, err := processPermissions(user, &diags, map[string]map[string][]bundle.PermissionDeclaration{})(path, permissions)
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

	result, declared, diags := useMaximumLevel(dyn.NewPath(), dyn.V([]dyn.Value{viewer, lower, higher}))
	require.Empty(t, diags)
	assert.Equal(t, map[string][]bundle.PermissionDeclaration{
		"user_name:viewer@example.com": {{Location: viewerLoc[0], Level: "CAN_VIEW"}},
		"group_name:users": {
			{Location: viewerLoc[0], Level: "CAN_VIEW"},
			{Location: managerLoc[0], Level: "CAN_MANAGE"},
		},
	}, declared)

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
			result, declared, diags := useMaximumLevel(dyn.NewPath(), dyn.V([]dyn.Value{first, second}))
			require.Empty(t, diags)
			assert.Len(t, declared["service_principal_name:"+principal], 2)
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

func TestUseMaximumLevelRecordsOnlyLocatedDeclarations(t *testing.T) {
	loc := []diag.Location{{File: "databricks.yml", Line: 10}}
	declared := dyn.NewValue(map[string]dyn.Value{"level": dyn.V("CAN_VIEW"), "user_name": dyn.V("a@example.com")}, loc)
	withoutLevel := dyn.NewValue(map[string]dyn.Value{"user_name": dyn.V("a@example.com")}, loc)
	added := dyn.V(map[string]dyn.Value{"level": dyn.V("CAN_MANAGE"), "group_name": dyn.V("admins")})

	_, declarations, _ := useMaximumLevel(dyn.NewPath(), dyn.V([]dyn.Value{declared, withoutLevel, added}))
	assert.Equal(t, map[string][]bundle.PermissionDeclaration{
		"user_name:a@example.com": {{Location: loc[0], Level: "CAN_VIEW"}},
		"group_name:admins":       nil,
	}, declarations)
}

func TestRecordDeclarationsAcrossRuns(t *testing.T) {
	const key = "resources.jobs.job"
	first := bundle.PermissionDeclaration{Location: diag.Location{File: "databricks.yml", Line: 1}, Level: "CAN_MANAGE"}
	second := bundle.PermissionDeclaration{Location: diag.Location{File: "databricks.yml", Line: 2}, Level: "CAN_MANAGE_RUN"}
	python := bundle.PermissionDeclaration{Location: diag.Location{File: "resources.py", Line: 3}, Level: "CAN_VIEW"}
	declarations := map[string]map[string][]bundle.PermissionDeclaration{}

	recordDeclarations(declarations, key, map[string][]bundle.PermissionDeclaration{"user_name:a": {first, second}, "user_name:b": {first}})
	assert.Equal(t, map[string][]bundle.PermissionDeclaration{"user_name:a": {first, second}}, declarations[key])

	// The next run sees the merged entry and a grant Python added: both earlier declarations stay.
	recordDeclarations(declarations, key, map[string][]bundle.PermissionDeclaration{"user_name:a": {first, python}, "user_name:b": {first}})
	assert.Equal(t, map[string][]bundle.PermissionDeclaration{"user_name:a": {first, second, python}}, declarations[key])

	// A winner that lost its location is still present, so its record stays.
	recordDeclarations(declarations, key, map[string][]bundle.PermissionDeclaration{"user_name:a": nil})
	assert.Equal(t, map[string][]bundle.PermissionDeclaration{"user_name:a": {first, second, python}}, declarations[key])

	// An entry repeated through a YAML alias has one location, and still counts twice.
	recordDeclarations(declarations, "resources.jobs.alias", map[string][]bundle.PermissionDeclaration{"user_name:a": {first, first}})
	assert.Equal(t, map[string][]bundle.PermissionDeclaration{"user_name:a": {first, first}}, declarations["resources.jobs.alias"])
	recordDeclarations(declarations, "resources.jobs.alias", map[string][]bundle.PermissionDeclaration{"user_name:a": {first}})
	assert.Equal(t, map[string][]bundle.PermissionDeclaration{"user_name:a": {first, first}}, declarations["resources.jobs.alias"])
	delete(declarations, "resources.jobs.alias")

	// A principal that a mutator removed has no record.
	recordDeclarations(declarations, key, map[string][]bundle.PermissionDeclaration{"user_name:b": {first}})
	assert.NotContains(t, declarations, key)
}

func TestFixPermissionsKeepsRecordsOfResourcesItDoesNotSee(t *testing.T) {
	loc := []diag.Location{{File: "databricks.yml", Line: 1}}
	entry := func(line int) dyn.Value {
		return dyn.NewValue(map[string]dyn.Value{"level": dyn.V("CAN_VIEW"), "user_name": dyn.V("a@example.com")}, []diag.Location{{File: "databricks.yml", Line: line}})
	}
	job := func(permissions ...dyn.Value) dyn.Value {
		v := map[string]dyn.Value{"name": dyn.V("job")}
		if permissions != nil {
			v["permissions"] = dyn.V(permissions)
		}
		return dyn.NewValue(v, loc)
	}
	b := &bundle.Bundle{}
	b.Config.Workspace.CurrentUser = &config.User{User: &iam.User{UserName: "me@example.com"}}
	setJobs := func(jobs map[string]dyn.Value) {
		require.NoError(t, b.Config.Mutate(func(v dyn.Value) (dyn.Value, error) {
			return dyn.Set(v, "resources", dyn.V(map[string]dyn.Value{"jobs": dyn.V(jobs)}))
		}))
	}

	setJobs(map[string]dyn.Value{"a": job(entry(1), entry(2)), "b": job(entry(3), entry(4))})
	require.Empty(t, bundle.Apply(t.Context(), b, FixPermissions()))
	require.Len(t, b.PermissionDeclarations, 2)

	// A run that sees only job a, as the one after Python mutators does, keeps job b's record;
	// job a lost its permissions, so its record goes.
	setJobs(map[string]dyn.Value{"a": job()})
	require.Empty(t, bundle.Apply(t.Context(), b, FixPermissions()))
	assert.Equal(t, []string{"resources.jobs.b"}, slices.Collect(maps.Keys(b.PermissionDeclarations)))
}
