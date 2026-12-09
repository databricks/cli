package phases

import (
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestApprovalForDeployRejectsUnsupportedAdoption(t *testing.T) {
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
		"resources.jobs.job1.permissions",
		"resources.secret_scopes.scope1.permissions",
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
					approved, err := approvalForDeploy(t.Context(), &bundle.Bundle{AutoApprove: test.autoApprove}, plan)
					require.EqualError(t, err, "cannot adopt "+resourceKey+": resource type does not support adoption")
					assert.False(t, approved)
				})
			}
		})
	}
}

func TestApprovalForDeployAllowsConfiguredAdoption(t *testing.T) {
	plan := &deployplan.Plan{Plan: map[string]*deployplan.PlanEntry{
		"resources.schemas.schema1.grants": {
			Action:    deployplan.Update,
			Import:    true,
			StateOnly: true,
		},
	}}
	approved, err := approvalForDeploy(t.Context(), &bundle.Bundle{}, plan)
	require.NoError(t, err)
	assert.True(t, approved)
}
