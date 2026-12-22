package phases

import (
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/libs/structs/structvar"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestApprovalForDeployRejectsUnsupportedAdoption(t *testing.T) {
	adapters, err := dresources.InitAll(nil)
	require.NoError(t, err)
	tests := []struct {
		name        string
		stateOnly   bool
		autoApprove bool
	}{
		{
			name: "update",
		},
		{
			name:      "state-only update",
			stateOnly: true,
		},
		{
			name:        "auto-approved update",
			autoApprove: true,
		},
		{
			name:        "auto-approved state-only update",
			stateOnly:   true,
			autoApprove: true,
		},
	}
	for _, resourceKey := range []string{
		"resources.jobs.job1",
		"resources.secret_scopes.scope1",
		"resources.jobs.job1.grants",
		"resources.unknown.resource1.grants",
	} {
		t.Run(resourceKey, func(t *testing.T) {
			for _, test := range tests {
				t.Run(test.name, func(t *testing.T) {
					plan := &deployplan.Plan{Plan: map[string]*deployplan.PlanEntry{
						resourceKey: {
							Action:    deployplan.Update,
							Import:    true,
							StateOnly: test.stateOnly,
						},
					}}
					deployment := &bundle.Bundle{AutoApprove: test.autoApprove}
					deployment.DeploymentBundle.Adapters = adapters
					approved, err := approvalForDeploy(t.Context(), deployment, plan)
					require.EqualError(t, err, "cannot adopt "+resourceKey+": resource type does not support adoption")
					assert.False(t, approved)
				})
			}
		})
	}
}

func TestApprovalForDeployAllowsUpdateOnlyAdoption(t *testing.T) {
	adapters, err := dresources.InitAll(nil)
	require.NoError(t, err)
	for _, resourceKey := range []string{
		"resources.schemas.schema1.grants",
		"resources.jobs.job1.permissions",
		"resources.secret_scopes.scope1.permissions",
	} {
		t.Run(resourceKey, func(t *testing.T) {
			plan := &deployplan.Plan{Plan: map[string]*deployplan.PlanEntry{
				resourceKey: {
					Action: deployplan.Update,
					Import: true,
				},
			}}
			deployment := &bundle.Bundle{}
			deployment.DeploymentBundle.Adapters = adapters
			plan.Plan[resourceKey].NewState = &structvar.StructVarJSON{Value: []byte(`{}`)}
			plan.Plan[resourceKey].RemoteState = &dresources.GrantsState{}
			for _, stateOnly := range []bool{false, true} {
				for _, autoApprove := range []bool{false, true} {
					plan.Plan[resourceKey].StateOnly = stateOnly
					deployment.AutoApprove = autoApprove
					approved, err := approvalForDeploy(t.Context(), deployment, plan)
					require.NoError(t, err)
					assert.True(t, approved)
				}
			}
		})
	}
}
