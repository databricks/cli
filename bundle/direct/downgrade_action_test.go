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

func TestDowngradeAction(t *testing.T) {
	adapter, err := dresources.NewAdapter(dresources.SupportedResources["jobs"], "jobs", nil)
	require.NoError(t, err)

	// The job as deployed: description resolved to the value already in state.
	value := &jobs.JobSettings{Name: "consumer", Description: "by alice"}
	placeholder := func() *deployplan.ChangeDesc {
		return &deployplan.ChangeDesc{Action: deployplan.Update, Old: "by alice", New: "by ${resources.jobs.other.creator_user_name}", Remote: "by alice"}
	}

	for _, tt := range []struct {
		name  string
		entry *deployplan.PlanEntry
		want  deployplan.ActionType
	}{
		{
			name: "reference resolved to the saved value",
			entry: &deployplan.PlanEntry{
				Action:    deployplan.Update,
				DependsOn: []deployplan.DependsOnEntry{{Node: "resources.jobs.updated"}},
				Changes:   deployplan.Changes{"description": placeholder()},
			},
			want: deployplan.Skip,
		},
		{
			name: "another change remains",
			entry: &deployplan.PlanEntry{Action: deployplan.Recreate, Changes: deployplan.Changes{
				"description": func() *deployplan.ChangeDesc { ch := placeholder(); ch.Action = deployplan.Recreate; return ch }(),
				"name":        {Action: deployplan.Update, Old: "old", New: "consumer", Remote: "old"},
			}},
			want: deployplan.Update,
		},
		{
			name: "remote drifted from the saved value",
			entry: &deployplan.PlanEntry{Action: deployplan.Update, Changes: deployplan.Changes{
				"description": func() *deployplan.ChangeDesc { ch := placeholder(); ch.Remote = "by bob"; return ch }(),
			}},
			want: deployplan.Update,
		},
		{
			name:  "action not explained by the changes",
			entry: &deployplan.PlanEntry{Action: deployplan.UpdateWithID, Changes: deployplan.Changes{"description": placeholder()}},
			want:  deployplan.UpdateWithID,
		},
		{
			name: "dependency recreated",
			entry: &deployplan.PlanEntry{
				Action:    deployplan.Update,
				DependsOn: []deployplan.DependsOnEntry{{Node: "resources.jobs.recreated"}},
				Changes:   deployplan.Changes{"description": placeholder()},
			},
			want: deployplan.Update,
		},
		{
			name:  "found at a new ID",
			entry: &deployplan.PlanEntry{Action: deployplan.Update, ID: "new-id", Changes: deployplan.Changes{"description": placeholder()}},
			want:  deployplan.Update,
		},
		{
			name:  "state-only update",
			entry: &deployplan.PlanEntry{Action: deployplan.Update, StateOnly: true, Changes: deployplan.Changes{"description": placeholder()}},
			want:  deployplan.Update,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, downgradeAction(t.Context(), adapter, "resources.jobs.consumer", tt.entry, value, testPlan()))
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
	assert.Equal(t, deployplan.Update, downgradeAction(t.Context(), adapter, "resources.jobs.consumer", entry, value, testPlan()))
	assert.Equal(t, deployplan.Skip, entry.Changes["description"].Action)
	assert.Equal(t, deployplan.ReasonResolvedUnchanged, entry.Changes["description"].Reason)
	assert.Equal(t, deployplan.Update, entry.Changes["name"].Action)
}

func TestSameValue(t *testing.T) {
	// Values as a plan file decodes them, against the typed resolved values.
	assert.True(t, sameValue(int64(1796395850123), float64(1796395850123)))
	assert.True(t, sameValue(&jobs.JobEmailNotifications{OnStart: []string{"a"}}, map[string]any{"on_start": []any{"a"}}))
	assert.False(t, sameValue(int64(1), float64(2)))
	// A number beyond 2^53 lost digits in the plan file: 9007199254740993 reads back as
	// 9007199254740992, which must not match a resolved 9007199254740992.
	assert.False(t, sameValue(int64(9007199254740992), float64(9007199254740993)))
	assert.False(t, sameValue(int64(9007199254740992), map[string]any{"job_id": float64(9007199254740993)}))
	assert.True(t, sameValue(nil, nil))
	assert.False(t, sameValue("", nil))
}
