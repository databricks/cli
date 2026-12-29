package dms

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDeploymentWithSiblingTargetsDecodesTheTargets(t *testing.T) {
	var d deploymentWithSiblingTargets
	err := json.Unmarshal([]byte(`{
		"display_name": "my_bundle",
		"last_version_id": "3",
		"sibling_targets": [{"target_name": "prod", "deployment_id": "123"}]
	}`), &d)

	require.NoError(t, err)
	assert.Equal(t, "my_bundle", d.Deployment.DisplayName)
	assert.Equal(t, "3", d.Deployment.LastVersionId)
	assert.Equal(t, []SiblingTarget{{TargetName: "prod", DeploymentID: "123"}}, d.SiblingTargets)
	assert.NoError(t, d.SiblingTargetsErr)
}

func TestDeploymentWithSiblingTargetsKeepsTheDeploymentWhenTheTargetsDoNotDecode(t *testing.T) {
	var d deploymentWithSiblingTargets
	// deployment_id as a JSON number rather than the string the service sends for an int64.
	err := json.Unmarshal([]byte(`{
		"display_name": "my_bundle",
		"last_version_id": "3",
		"sibling_targets": [{"target_name": "prod", "deployment_id": 123}]
	}`), &d)

	require.NoError(t, err)
	assert.Equal(t, "my_bundle", d.Deployment.DisplayName)
	assert.Equal(t, "3", d.Deployment.LastVersionId)
	assert.Nil(t, d.SiblingTargets)
	assert.Error(t, d.SiblingTargetsErr)
}
