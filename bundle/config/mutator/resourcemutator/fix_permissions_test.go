package resourcemutator

import (
	"testing"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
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

	result, diags := useMaximumLevel(dyn.NewPath(), dyn.V([]dyn.Value{viewer, lower, higher}))
	require.Empty(t, diags)

	permissions := result.MustSequence()
	require.Len(t, permissions, 2)
	assert.Equal(t, viewerLoc, permissions[0].Locations())
	assert.Equal(t, managerLoc, permissions[1].Locations())
	assert.Equal(t, "CAN_MANAGE", permissions[1].Get("level").MustString())
}

func TestUseMaximumLevelWarnsAboutIgnoredEntries(t *testing.T) {
	loc := []diag.Location{{File: "databricks.yml", Line: 10}}
	noLevel := dyn.NewValue(map[string]dyn.Value{"group_name": dyn.V("users")}, loc)
	noPrincipal := dyn.NewValue(map[string]dyn.Value{"level": dyn.V("CAN_VIEW")}, loc)
	several := dyn.NewValue(map[string]dyn.Value{
		"level":      dyn.V("CAN_VIEW"),
		"user_name":  dyn.V("viewer@example.com"),
		"group_name": dyn.V("users"),
	}, loc)
	// Copied from top-level permissions: no location, reported by WarnIgnoredBundlePermissions.
	copied := dyn.V(map[string]dyn.Value{"level": dyn.V("CAN_VIEW")})

	path := dyn.MustPathFromString("resources.jobs.my_job.permissions")
	result, diags := useMaximumLevel(path, dyn.V([]dyn.Value{noLevel, noPrincipal, several, copied}))

	permissions := result.MustSequence()
	require.Len(t, permissions, 1)
	assert.Equal(t, map[string]any{"level": "CAN_VIEW", "user_name": "viewer@example.com"}, permissions[0].AsAny())

	require.Len(t, diags, 3)
	assert.Equal(t, "permission without a level is ignored", diags[0].Summary)
	assert.Equal(t, "resources.jobs.my_job.permissions[0]", diags[0].Paths[0].String())
	assert.Equal(t, "permission without a principal is ignored", diags[1].Summary)
	assert.Equal(t, "permission names more than one principal", diags[2].Summary)
	assert.Equal(t, "Only user_name is used; group_name ignored. Use one entry per principal.", diags[2].Detail)
	assert.Equal(t, loc, diags[2].Locations)
}
