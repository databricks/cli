package phases

import (
	"encoding/json"
	"fmt"
	"io"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/structs/structvar"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestApprovalForDeployMixedAdoptions(t *testing.T) {
	adapters, err := dresources.InitAll(nil)
	require.NoError(t, err)
	tests := []struct {
		name      string
		stateOnly bool
		revokes   bool
	}{
		{
			name: "additive grants",
		},
		{
			name:      "matching grants",
			stateOnly: true,
		},
		{
			name:    "revoking grants",
			revokes: true,
		},
	}
	for _, test := range tests {
		for _, saved := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/saved=%t", test.name, saved), func(t *testing.T) {
				plan := deployplan.NewPlanDirect()
				for resourceKey, state := range map[string]any{
					"resources.jobs.job.permissions":            &dresources.PermissionsState{ObjectID: "/jobs/123"},
					"resources.secret_scopes.scope.permissions": &dresources.SecretScopeAclsState{ScopeName: "scope"},
				} {
					newState, err := structvar.NewStructVar(state, nil).ToJSON()
					require.NoError(t, err)
					plan.Plan[resourceKey] = &deployplan.PlanEntry{Action: deployplan.Update, Import: true, NewState: newState, RemoteState: state}
				}
				remote := &dresources.GrantsState{EmbeddedSlice: []catalog.PrivilegeAssignment{{Principal: "alice", Privileges: []catalog.Privilege{catalog.PrivilegeUseSchema}}}}
				desired := &dresources.GrantsState{EmbeddedSlice: remote.EmbeddedSlice}
				if test.revokes {
					desired.EmbeddedSlice = nil
				} else if !test.stateOnly {
					desired.EmbeddedSlice = []catalog.PrivilegeAssignment{{Principal: "alice", Privileges: []catalog.Privilege{catalog.PrivilegeUseSchema, catalog.PrivilegeCreateTable}}}
				}
				newState, err := structvar.NewStructVar(desired, nil).ToJSON()
				require.NoError(t, err)
				plan.Plan["resources.schemas.schema.grants"] = &deployplan.PlanEntry{
					Action: deployplan.Update, Import: true, StateOnly: test.stateOnly, NewState: newState, RemoteState: remote,
				}
				if saved {
					data, err := json.Marshal(plan)
					require.NoError(t, err)
					require.NoError(t, json.Unmarshal(data, plan))
				}
				ctx := cmdio.InContext(t.Context(), cmdio.NewTestIOWith(nil, io.Discard, io.Discard, cmdio.TestOptions{}))
				deployment := &bundle.Bundle{}
				deployment.DeploymentBundle.Adapters = adapters
				approved, err := approvalForDeploy(ctx, deployment, plan)
				if test.revokes {
					require.ErrorContains(t, err, "requires revoking existing grants")
					assert.False(t, approved)
				} else {
					require.NoError(t, err)
					assert.True(t, approved)
				}
			})
		}
	}
}

// Every group in approvalTable must be a resource type and needs a deploy message. Groups
// without a destroy message are listed explicitly, so adding a group to only one command
// is a visible choice here.
func TestApprovalTableEntries(t *testing.T) {
	supported := config.SupportedResources()
	var noDestroyMessage []string
	for _, e := range approvalTable {
		// A group that is not a resource type matches no action, so its messages never print.
		_, ok := supported[e.group]
		assert.True(t, ok, "group %s is not a resource type", e.group)
		assert.NotEmpty(t, e.deployMessage, "group %s has no deploy message", e.group)
		if e.destroyMessage == "" {
			noDestroyMessage = append(noDestroyMessage, e.group)
		}
	}

	// approvalTable says why each of these has none.
	assert.ElementsMatch(t, []string{"pipelines", "dashboards", "materialization_sets"}, noDestroyMessage)
}
