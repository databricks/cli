package resourcemutator

import (
	"testing"

	"github.com/databricks/cli/bundle/config/resources"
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

func TestProcessPermissionsKeepsDeclaredEntries(t *testing.T) {
	viewer := permission{level: "CAN_VIEW", userName: "viewer@example.com"}
	lower := permission{level: "CAN_VIEW", groupName: "users"}
	higher := permission{level: "CAN_MANAGE", groupName: "users"}

	result, sources := processPermissions("me@example.com", "jobs", []permission{viewer, lower, higher})

	assert.Equal(t, []permission{viewer, higher, {level: isOwner, userName: "me@example.com"}}, result)
	// The kept entries come from inputs 0 and 2; the added owner is new.
	assert.Equal(t, []int{0, 2, -1}, sources)
}

func TestFixPermissionsZeroOpsAgentKeepsDeployerAccess(t *testing.T) {
	const user = "deployer@example.com"
	processed, _ := processPermissions(user, "zero_ops_agents", []permission{
		{level: "CAN_MANAGE_INSIGHTS", userName: user},
	})
	assert.Equal(t, []permission{{level: "CAN_MANAGE", userName: user}}, processed)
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
	entry := func(key, level string) permission {
		if key == "user_name" {
			return permission{level: level, userName: principal}
		}
		return permission{level: level, servicePrincipalName: principal}
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			firstLevel := "CAN_VIEW"
			if tc.tie {
				firstLevel = "CAN_MANAGE"
			}
			input := []permission{entry(tc.firstKey, firstLevel), entry(tc.secondKey, "CAN_MANAGE")}
			result, sources := useMaximumLevel(input)
			require.Len(t, result, 1)
			if tc.tie {
				assert.Equal(t, entry(tc.firstKey, "CAN_MANAGE"), result[0])
				assert.Equal(t, []int{0}, sources)
			} else {
				assert.Equal(t, entry(tc.secondKey, "CAN_MANAGE"), result[0])
				assert.Equal(t, []int{1}, sources)
			}
		})
	}
}
