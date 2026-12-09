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

	result, err := useMaximumLevel(dyn.V([]dyn.Value{viewer, lower, higher}), "jobs")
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
		name, lowerKey, higherKey string
	}{
		{
			name:      "service principal has higher level",
			lowerKey:  "user_name",
			higherKey: "service_principal_name",
		},
		{
			name:      "user name has higher level",
			lowerKey:  "service_principal_name",
			higherKey: "user_name",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			lower := dyn.NewValue(map[string]dyn.Value{"level": dyn.V("CAN_VIEW"), tc.lowerKey: dyn.V(principal)}, []diag.Location{{File: "lower.yml", Line: 1}})
			higherLoc := []diag.Location{{File: "higher.yml", Line: 2}}
			higher := dyn.NewValue(map[string]dyn.Value{"level": dyn.V("CAN_MANAGE"), tc.higherKey: dyn.V(principal)}, higherLoc)
			result, err := useMaximumLevel(dyn.V([]dyn.Value{lower, higher}), "jobs")
			require.NoError(t, err)
			permissions := result.MustSequence()
			require.Len(t, permissions, 1)
			assert.Equal(t, "CAN_MANAGE", permissions[0].Get("level").MustString())
			assert.Equal(t, principal, permissions[0].Get(tc.higherKey).MustString())
			assert.Equal(t, higherLoc, permissions[0].Locations())
		})
	}
}
