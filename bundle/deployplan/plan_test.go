package deployplan_test

import (
	"encoding/json"
	"testing"

	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHasChange(t *testing.T) {
	tests := []struct {
		name    string
		changes deployplan.Changes
		path    string
		want    bool
	}{
		{
			name:    "nil changes",
			changes: nil,
			path:    "config",
			want:    false,
		},
		{
			name:    "actionable change matches prefix",
			changes: deployplan.Changes{"config.name": {Action: deployplan.Update}},
			path:    "config",
			want:    true,
		},
		{
			name:    "skip change is ignored",
			changes: deployplan.Changes{"config.traffic_config": {Action: deployplan.Skip}},
			path:    "config",
			want:    false,
		},
		{
			name: "skip alongside actionable change still reports",
			changes: deployplan.Changes{
				"config.traffic_config":  {Action: deployplan.Skip},
				"config.served_entities": {Action: deployplan.Update},
			},
			path: "config",
			want: true,
		},
		{
			name:    "no match for unrelated prefix",
			changes: deployplan.Changes{"tags.team": {Action: deployplan.Update}},
			path:    "config",
			want:    false,
		},
		{
			name:    "prefix respects path boundaries",
			changes: deployplan.Changes{"configuration": {Action: deployplan.Update}},
			path:    "config",
			want:    false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path, err := structpath.ParsePath(tt.path)
			require.NoError(t, err)
			assert.Equal(t, tt.want, tt.changes.HasChange(path))
		})
	}
}

func TestHasOnlySingleReason(t *testing.T) {
	parentRenamed := &deployplan.ChangeDesc{Action: deployplan.UpdateWithID, Reason: deployplan.ReasonParentRenamed}
	tests := []struct {
		name    string
		changes deployplan.Changes
		want    bool
	}{
		{
			name:    "parent renamed",
			changes: deployplan.Changes{"schema_name": parentRenamed},
			want:    true,
		},
		{
			name: "skip change is ignored",
			changes: deployplan.Changes{
				"schema_name":      parentRenamed,
				"storage_location": {Action: deployplan.Skip, Reason: "immutable_backend_value"},
			},
			want: true,
		},
		{
			name: "own field also changes",
			changes: deployplan.Changes{
				"schema_name": parentRenamed,
				"comment":     {Action: deployplan.Update},
			},
			want: false,
		},
		{
			name:    "own rename",
			changes: deployplan.Changes{"name": {Action: deployplan.UpdateWithID, Reason: "id_changes"}},
			want:    false,
		},
		{
			name: "only skipped changes",
			changes: deployplan.Changes{
				"name": {Action: deployplan.Skip, Reason: deployplan.ReasonRemoteAlreadySet},
			},
			want: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, tt.changes.HasOnlySingleReason(deployplan.ReasonParentRenamed))
		})
	}
}

func TestCountActionsRecreateWithoutDelete(t *testing.T) {
	entry := &deployplan.PlanEntry{
		Action:          deployplan.Recreate,
		DeleteStateOnly: true,
	}
	plan := &deployplan.Plan{Plan: map[string]*deployplan.PlanEntry{"resources.job_runs.a": entry}}
	assert.Equal(t, deployplan.ActionCounts{Create: 1}, plan.CountActions())
	// A recreate still creates a resource, so it must remain visible in plan output
	// and approval prompts even though its delete step only cleans up state.
	assert.False(t, entry.IsStateOnly())
	assert.False(t, plan.GetActions()[0].IsStateOnly())
	serialized, err := json.Marshal(entry)
	require.NoError(t, err)
	assert.JSONEq(t, `{"action":"recreate"}`, string(serialized))
}

func TestDeleteOutcomesAreRuntimeOnly(testingT *testing.T) {
	entry := &deployplan.PlanEntry{
		Action:          deployplan.Delete,
		Gone:            true,
		StateOnly:       true,
		DeleteStateOnly: true,
		Attempted:       true,
		Applied:         true,
		Deleted:         true,
		RecreateDeleted: true,
		Unbound:         true,
		UnboundReason:   assert.AnError,
	}
	serialized, err := json.Marshal(entry)
	require.NoError(testingT, err)
	assert.JSONEq(testingT, `{"action":"delete","gone":true,"state_only":true}`, string(serialized))
	var restoredEntry deployplan.PlanEntry
	require.NoError(testingT, json.Unmarshal(serialized, &restoredEntry))
	assert.Equal(testingT, deployplan.PlanEntry{Action: deployplan.Delete, Gone: true, StateOnly: true}, restoredEntry)

	plan := &deployplan.Plan{Plan: map[string]*deployplan.PlanEntry{"resources.jobs.a": entry}}
	actions := plan.GetActions()
	require.Len(testingT, actions, 1)
	assert.Equal(testingT, deployplan.Action{
		ResourceKey: "resources.jobs.a",
		ActionType:  deployplan.Delete,
		Gone:        true,
		StateOnly:   true,
		Attempted:   true,
		Applied:     true,
		Deleted:     true,
		Unbound:     true,
	}, actions[0])
	serialized, err = json.Marshal(actions[0])
	require.NoError(testingT, err)
	assert.JSONEq(testingT, `{"ResourceKey":"resources.jobs.a","ActionType":"delete","Gone":true,"StateOnly":true}`, string(serialized))
	var restoredAction deployplan.Action
	require.NoError(testingT, json.Unmarshal(serialized, &restoredAction))
	assert.Equal(testingT, deployplan.Action{
		ResourceKey: "resources.jobs.a",
		ActionType:  deployplan.Delete,
		Gone:        true,
		StateOnly:   true,
	}, restoredAction)
}

func TestCountApplied(t *testing.T) {
	assert.False(t, (&deployplan.Plan{}).HasAttempted())

	tests := []struct {
		name  string
		entry deployplan.PlanEntry
		want  deployplan.AppliedCounts
	}{
		{
			name:  "create applied",
			entry: deployplan.PlanEntry{Action: deployplan.Create, Attempted: true, Applied: true},
			want:  deployplan.AppliedCounts{ActionCounts: deployplan.ActionCounts{Create: 1}},
		},
		{
			name:  "create attempted but failed",
			entry: deployplan.PlanEntry{Action: deployplan.Create, Attempted: true},
			want:  deployplan.AppliedCounts{Failed: 1},
		},
		{
			name:  "create never reached is neither applied nor failed",
			entry: deployplan.PlanEntry{Action: deployplan.Create},
			want:  deployplan.AppliedCounts{},
		},
		{
			name:  "update applied counts as changed",
			entry: deployplan.PlanEntry{Action: deployplan.Update, Attempted: true, Applied: true},
			want:  deployplan.AppliedCounts{ActionCounts: deployplan.ActionCounts{Change: 1}},
		},
		{
			name:  "re-key applied is unchanged",
			entry: deployplan.PlanEntry{Action: deployplan.UpdateWithID, StateOnly: true, Attempted: true, Applied: true},
			want:  deployplan.AppliedCounts{ActionCounts: deployplan.ActionCounts{Unchanged: 1}},
		},
		{
			name: "delete applied",
			entry: deployplan.PlanEntry{
				Action:    deployplan.Delete,
				Attempted: true,
				Applied:   true,
				Deleted:   true,
			},
			want: deployplan.AppliedCounts{ActionCounts: deployplan.ActionCounts{Delete: 1}},
		},
		{
			name: "already-missing delete only clears state",
			entry: deployplan.PlanEntry{
				Action:    deployplan.Delete,
				Attempted: true,
				Applied:   true,
			},
		},
		{
			name:  "delete attempted but failed",
			entry: deployplan.PlanEntry{Action: deployplan.Delete, Attempted: true},
			want:  deployplan.AppliedCounts{Failed: 1},
		},
		{
			name: "unbound delete is not also counted as deleted",
			entry: deployplan.PlanEntry{
				Action:    deployplan.Delete,
				Attempted: true,
				Applied:   true,
				Deleted:   true,
				Unbound:   true,
			},
			want: deployplan.AppliedCounts{Unbound: 1},
		},
		{
			name: "failed delete is not also counted as unbound or deleted",
			entry: deployplan.PlanEntry{
				Action:    deployplan.Delete,
				Attempted: true,
				Deleted:   true,
				Unbound:   true,
			},
			want: deployplan.AppliedCounts{Failed: 1},
		},
		{
			name: "unattempted delete is not counted as unbound or deleted",
			entry: deployplan.PlanEntry{
				Action:  deployplan.Delete,
				Deleted: true,
				Unbound: true,
			},
			want: deployplan.AppliedCounts{},
		},
		{
			name:  "state-only delete is excluded",
			entry: deployplan.PlanEntry{Action: deployplan.Delete, StateOnly: true, Attempted: true},
			want:  deployplan.AppliedCounts{},
		},
		{
			name:  "recreate applied counts as both create and delete",
			entry: deployplan.PlanEntry{Action: deployplan.Recreate, Attempted: true, Applied: true, RecreateDeleted: true},
			want:  deployplan.AppliedCounts{ActionCounts: deployplan.ActionCounts{Create: 1, Delete: 1}},
		},
		{
			name:  "recreate parent-managed resource without deleting it",
			entry: deployplan.PlanEntry{Action: deployplan.Recreate, Attempted: true, Applied: true},
			want:  deployplan.AppliedCounts{ActionCounts: deployplan.ActionCounts{Create: 1}},
		},
		{
			name:  "recreate delete failed",
			entry: deployplan.PlanEntry{Action: deployplan.Recreate, Attempted: true},
			want:  deployplan.AppliedCounts{Failed: 1},
		},
		{
			name:  "recreate create failed after deleting old resource",
			entry: deployplan.PlanEntry{Action: deployplan.Recreate, Attempted: true, RecreateDeleted: true},
			want:  deployplan.AppliedCounts{ActionCounts: deployplan.ActionCounts{Delete: 1}, Failed: 1},
		},
		{
			name:  "skip is unchanged regardless of attempt",
			entry: deployplan.PlanEntry{Action: deployplan.Skip},
			want:  deployplan.AppliedCounts{ActionCounts: deployplan.ActionCounts{Unchanged: 1}},
		},
		{
			name: "skip attempted is unchanged",
			entry: deployplan.PlanEntry{
				Action:    deployplan.Skip,
				Attempted: true,
				Applied:   true,
			},
			want: deployplan.AppliedCounts{
				ActionCounts: deployplan.ActionCounts{Unchanged: 1},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := &deployplan.Plan{Plan: map[string]*deployplan.PlanEntry{"resources.jobs.a": &tt.entry}}
			assert.Equal(t, tt.want, p.CountApplied())
			assert.Equal(t, tt.entry.Attempted, p.HasAttempted())
		})
	}
}

func TestCountAppliedTopLevelDeletes(t *testing.T) {
	assert.Empty(t, (&deployplan.Plan{}).CountAppliedTopLevelDeletes())
	plan := &deployplan.Plan{Plan: map[string]*deployplan.PlanEntry{
		"resources.jobs.deleted": {
			Action:    deployplan.Delete,
			Attempted: true,
			Applied:   true,
			Deleted:   true,
		},
		"resources.jobs.failed": {
			Action:    deployplan.Delete,
			Attempted: true,
		},
		"resources.jobs.deleted.permissions": {
			Action:    deployplan.Delete,
			Attempted: true,
			Applied:   true,
			Deleted:   true,
		},
		"resources.jobs.unbound": {
			Action:    deployplan.Delete,
			Attempted: true,
			Applied:   true,
			Unbound:   true,
		},
		"resources.jobs.unbound.permissions": {
			Action:    deployplan.Delete,
			Attempted: true,
			Applied:   true,
			Unbound:   true,
		},
		"resources.jobs.neutral_cleanup": {
			Action:    deployplan.Delete,
			Attempted: true,
			Applied:   true,
		},
		"resources.jobs.neutral_cleanup.permissions": {
			Action:    deployplan.Delete,
			Attempted: true,
			Applied:   true,
		},
		"resources.jobs.failed.permissions": {
			Action:    deployplan.Delete,
			Attempted: true,
		},
		"resources.jobs.gone": {
			Action:    deployplan.Delete,
			Gone:      true,
			Attempted: true,
			Applied:   true,
		},
		"resources.job_runs.state_only": {
			Action:    deployplan.Delete,
			StateOnly: true,
			Attempted: true,
			Applied:   true,
		},
		"resources.jobs.unreached": {
			Action: deployplan.Delete,
		},
		"resources.jobs.created": {
			Action:    deployplan.Create,
			Attempted: true,
			Applied:   true,
		},
		"resources.jobs.failed_create": {
			Action:    deployplan.Create,
			Attempted: true,
		},
		"resources.jobs.changed": {
			Action:    deployplan.Update,
			Attempted: true,
			Applied:   true,
		},
		"resources.jobs.failed_update": {
			Action:    deployplan.Update,
			Attempted: true,
		},
		"resources.jobs.failed_recreate_after_delete": {
			Action:          deployplan.Recreate,
			Attempted:       true,
			RecreateDeleted: true,
		},
		"resources.jobs.failed_recreate_delete": {
			Action:    deployplan.Recreate,
			Attempted: true,
		},
		"resources.jobs.rekeyed": {
			Action:    deployplan.UpdateWithID,
			StateOnly: true,
			Attempted: true,
			Applied:   true,
		},
		"resources.jobs.skipped": {
			Action: deployplan.Skip,
		},
		"resources.jobs.undefined": {},
	}}
	originalEntries := make(map[string]deployplan.PlanEntry, len(plan.Plan))
	for key, entry := range plan.Plan {
		originalEntries[key] = *entry
	}
	unrestricted := plan.CountApplied()
	assert.Equal(t, deployplan.AppliedCounts{
		Create:    1,
		Change:    1,
		Delete:    3,
		Unchanged: 3,
		Failed:    6,
		Unbound:   2,
	}, unrestricted)
	want := deployplan.AppliedCounts{
		Delete:  1,
		Failed:  1,
		Unbound: 1,
	}
	assert.Equal(t, want, plan.CountAppliedTopLevelDeletes())
	deletes := &deployplan.Plan{Plan: map[string]*deployplan.PlanEntry{
		"resources.jobs.deleted":         plan.Plan["resources.jobs.deleted"],
		"resources.jobs.failed":          plan.Plan["resources.jobs.failed"],
		"resources.jobs.unbound":         plan.Plan["resources.jobs.unbound"],
		"resources.jobs.neutral_cleanup": plan.Plan["resources.jobs.neutral_cleanup"],
	}}
	assert.Equal(t, deletes.CountApplied(), plan.CountAppliedTopLevelDeletes())
	assert.Equal(t, unrestricted, plan.CountApplied())
	assert.Len(t, plan.Plan, len(originalEntries))
	for key, original := range originalEntries {
		assert.Equal(t, original, *plan.Plan[key], key)
	}
}
