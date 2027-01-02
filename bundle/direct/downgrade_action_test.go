package direct

import (
	"testing"

	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testPlan has a recreated job and an updated one, as dependencies of the entry under test.
func testPlan() *deployplan.Plan {
	plan := deployplan.NewPlanDirect()
	plan.Plan["resources.jobs.recreated"] = &deployplan.PlanEntry{Action: deployplan.Recreate}
	plan.Plan["resources.jobs.updated"] = &deployplan.PlanEntry{Action: deployplan.Update}
	return plan
}

// placeholderChange is the change the planner reports for a description that references a
// field unknown at plan time: New is the placeholder, Old the deployed "by alice".
func placeholderChange(action deployplan.ActionType, remote string) *deployplan.ChangeDesc {
	return &deployplan.ChangeDesc{Action: action, Old: "by alice", New: "by ${resources.jobs.other.creator_user_name}", Remote: remote}
}

func TestDowngradeAction(t *testing.T) {
	adapter, err := dresources.NewAdapter(dresources.SupportedResources["jobs"], "jobs", nil)
	require.NoError(t, err)

	// The job as deployed: description resolved to the value already in state.
	value := &jobs.JobSettings{Name: "consumer", Description: "by alice"}
	for _, tt := range []struct {
		name  string
		entry *deployplan.PlanEntry
		// refTargets are the resources that references resolved at apply point to.
		refTargets []string
		// want is the entry's action after the call, and wantStateOnly whether it is a state-only
		// update: nothing is left to send.
		want          deployplan.ActionType
		wantStateOnly bool
		// wantChangesID is the entry's ChangesID after the call: a lowered entry keeps its ID.
		wantChangesID bool
	}{
		{
			name: "reference resolved to the saved value",
			entry: &deployplan.PlanEntry{
				Action:    deployplan.Update,
				DependsOn: []deployplan.DependsOnEntry{{Node: "resources.jobs.updated"}},
				Changes:   deployplan.Changes{"description": placeholderChange(deployplan.Update, "by alice")},
			},
			want:          deployplan.Update,
			wantStateOnly: true,
		},
		{
			name: "another change remains",
			entry: &deployplan.PlanEntry{Action: deployplan.Recreate, Changes: deployplan.Changes{
				"description": placeholderChange(deployplan.Recreate, "by alice"),
				"name":        {Action: deployplan.Update, Old: "old", New: "consumer", Remote: "old"},
			}},
			want: deployplan.Update,
		},
		{
			// A saved plan from another CLI version can carry an action this one does not know.
			name: "change with an unknown action remains",
			entry: &deployplan.PlanEntry{Action: deployplan.Update, Changes: deployplan.Changes{
				"description": placeholderChange(deployplan.Update, "by alice"),
				"name":        {Action: "update_id", Old: "old", New: "consumer", Remote: "old"},
			}},
			want:          deployplan.Update,
			wantStateOnly: true,
		},
		{
			name: "remote drifted from the saved value",
			entry: &deployplan.PlanEntry{Action: deployplan.Update, Changes: deployplan.Changes{
				"description": placeholderChange(deployplan.Update, "by bob"),
			}},
			want: deployplan.Update,
		},
		{
			name:  "action not explained by the changes",
			entry: &deployplan.PlanEntry{Action: deployplan.Recreate, Changes: deployplan.Changes{"description": placeholderChange(deployplan.Update, "by alice")}},
			want:  deployplan.Recreate,
		},
		{
			// The rename is left once the made-up recreate is dropped; lowering to a plain
			// update would send it without changing the ID.
			name: "recreate with a change that may move the ID",
			entry: &deployplan.PlanEntry{Action: deployplan.Recreate, Changes: deployplan.Changes{
				"description": placeholderChange(deployplan.Recreate, "by alice"),
				"name":        {Action: deployplan.Update, ChangesID: true, Old: "old-name", New: "consumer", Remote: "old-name"},
			}},
			want: deployplan.Recreate,
		},
		{
			// A placeholder in the name, which the ID is made from, resolved to the saved name:
			// the ID stays, like the object_id of permissions under a lowered recreate.
			name: "made-up change to an ID field",
			entry: &deployplan.PlanEntry{Action: deployplan.Update, ChangesID: true, Changes: deployplan.Changes{
				"name": {Action: deployplan.Update, ChangesID: true, Old: "consumer", New: "${resources.jobs.other.name}", Remote: "consumer"},
			}},
			want:          deployplan.Update,
			wantStateOnly: true,
		},
		{
			// Lowered to the same action: the real change still needs an update, but not a new ID.
			name: "made-up change to an ID field next to a real change",
			entry: &deployplan.PlanEntry{Action: deployplan.Update, ChangesID: true, Changes: deployplan.Changes{
				"name":        {Action: deployplan.Update, ChangesID: true, Old: "consumer", New: "${resources.jobs.other.name}", Remote: "consumer"},
				"description": {Action: deployplan.Update, Old: "old", New: "by alice", Remote: "old"},
			}},
			want: deployplan.Update,
		},
		{
			name: "update with a real change to an ID field",
			entry: &deployplan.PlanEntry{Action: deployplan.Update, ChangesID: true, Changes: deployplan.Changes{
				"description": placeholderChange(deployplan.Update, "by alice"),
				"name":        {Action: deployplan.Update, ChangesID: true, Old: "old-name", New: "consumer", Remote: "old-name"},
			}},
			want:          deployplan.Update,
			wantChangesID: true,
		},
		{
			name: "dependency recreated",
			entry: &deployplan.PlanEntry{
				Action:    deployplan.Update,
				DependsOn: []deployplan.DependsOnEntry{{Node: "resources.jobs.recreated"}},
				Changes:   deployplan.Changes{"description": placeholderChange(deployplan.Update, "by alice")},
			},
			want: deployplan.Update,
		},
		{
			// A reference carried over from a block of the updated job points to the recreated one.
			name: "reference target recreated",
			entry: &deployplan.PlanEntry{
				Action:    deployplan.Update,
				DependsOn: []deployplan.DependsOnEntry{{Node: "resources.jobs.updated"}},
				Changes:   deployplan.Changes{"description": placeholderChange(deployplan.Update, "by alice")},
			},
			refTargets: []string{"resources.jobs.recreated"},
			want:       deployplan.Update,
		},
		{
			name:          "found at a new ID",
			entry:         &deployplan.PlanEntry{Action: deployplan.Update, ID: "new-id", ChangesID: true, Changes: deployplan.Changes{"description": placeholderChange(deployplan.Update, "by alice")}},
			want:          deployplan.Update,
			wantChangesID: true,
		},
		{
			// The workspace already has the other change, so nothing is left to send.
			name: "a state-only change remains",
			entry: &deployplan.PlanEntry{Action: deployplan.Update, Changes: deployplan.Changes{
				"description": placeholderChange(deployplan.Update, "by alice"),
				"name":        {Action: deployplan.Update, StateOnly: true, Reason: deployplan.ReasonRemoteAlreadySet, Old: "old", New: "consumer", Remote: "consumer"},
			}},
			want:          deployplan.Update,
			wantStateOnly: true,
		},
		{
			name:          "state-only update",
			entry:         &deployplan.PlanEntry{Action: deployplan.Update, StateOnly: true, Changes: deployplan.Changes{"description": placeholderChange(deployplan.Update, "by alice")}},
			want:          deployplan.Update,
			wantStateOnly: true,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			planned, plannedStateOnly := tt.entry.Action, tt.entry.StateOnly
			lowered := downgradeAction(t.Context(), adapter, "resources.jobs.consumer", tt.entry, value, testPlan(), tt.refTargets)
			assert.Equal(t, tt.want, tt.entry.Action)
			assert.Equal(t, tt.wantStateOnly, tt.entry.StateOnly)
			assert.Equal(t, tt.want != planned || tt.wantStateOnly != plannedStateOnly, lowered)
			assert.Equal(t, tt.wantChangesID, tt.entry.ChangesID)
		})
	}
}

// A made-up change is marked Skip, so adapters that check entry.Changes don't act on it; a
// change that stays is left as planned.
func TestDowngradeActionMarksMadeUpChanges(t *testing.T) {
	adapter, err := dresources.NewAdapter(dresources.SupportedResources["jobs"], "jobs", nil)
	require.NoError(t, err)

	value := &jobs.JobSettings{Name: "consumer", Description: "by alice"}
	entry := &deployplan.PlanEntry{Action: deployplan.Update, Changes: deployplan.Changes{
		"description": {Action: deployplan.Update, Old: "by alice", New: "by ${resources.jobs.other.creator_user_name}", Remote: "by alice"},
		"name":        {Action: deployplan.Update, Old: "old", New: "consumer", Remote: "old"},
	}}
	assert.False(t, downgradeAction(t.Context(), adapter, "resources.jobs.consumer", entry, value, testPlan(), nil))
	assert.Equal(t, deployplan.Update, entry.Action)
	assert.Equal(t, deployplan.Skip, entry.Changes["description"].Action)
	assert.Equal(t, deployplan.ReasonResolvedUnchanged, entry.Changes["description"].Reason)
	assert.Equal(t, deployplan.Update, entry.Changes["name"].Action)
}
