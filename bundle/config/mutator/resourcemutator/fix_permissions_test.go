package resourcemutator

import (
	"testing"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/stretchr/testify/assert"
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

func TestProcessPermissionsKeepsDeclaredEntries(t *testing.T) {
	viewer := permission{level: "CAN_VIEW", userName: "viewer@example.com"}
	lower := permission{level: "CAN_VIEW", groupName: "users"}
	higher := permission{level: "CAN_MANAGE", groupName: "users"}

	result, sources := processPermissions("me@example.com", "jobs", []permission{viewer, lower, higher})

	assert.Equal(t, []permission{viewer, higher, {level: isOwner, userName: "me@example.com"}}, result)
	// The kept entries come from inputs 0 and 2; the added owner is new.
	assert.Equal(t, []int{0, 2, -1}, sources)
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
