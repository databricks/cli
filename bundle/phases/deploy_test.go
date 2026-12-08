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
		{name: "update"},
		{name: "state-only update", stateOnly: true},
		{name: "auto-approved update", autoApprove: true},
		{name: "auto-approved state-only update", stateOnly: true, autoApprove: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			plan := &deployplan.Plan{Plan: map[string]*deployplan.PlanEntry{
				"resources.jobs.job1": {
					Action:    deployplan.Update,
					Import:    true,
					StateOnly: test.stateOnly,
				},
			}}
			approved, err := approvalForDeploy(t.Context(), &bundle.Bundle{AutoApprove: test.autoApprove}, plan)
			require.EqualError(t, err, "cannot adopt resources.jobs.job1: only grants resources support adoption")
			assert.False(t, approved)
		})
	}
}
