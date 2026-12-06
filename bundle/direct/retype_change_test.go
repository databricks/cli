package direct

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/libs/structs/structdiff"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Change values read from a plan file get the types a plan in memory has, so apply compares
// them with resolved values the same way. A number beyond 2^53 stays exact.
func TestRetypeChangeFromPlanFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "plan.json")
	plan := deployplan.NewPlanDirect()
	plan.Plan["resources.jobs.foo"] = &deployplan.PlanEntry{Action: deployplan.Update, Changes: deployplan.Changes{
		"timeout_seconds":     {Action: deployplan.Update, Old: 9007199254740993, Remote: 9007199254740993},
		"email_notifications": {Action: deployplan.Update, Old: jobs.JobEmailNotifications{OnStart: []string{"a"}}},
		"description":         {Action: deployplan.Update, Old: "saved", New: "${resources.jobs.bar.creator_user_name}"},
	}}
	data, err := json.Marshal(plan)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, data, 0o600))
	loaded, err := deployplan.LoadPlanFromFile(path)
	require.NoError(t, err)

	stateType := reflect.TypeFor[*jobs.JobSettings]()
	for pathString, ch := range loaded.Plan["resources.jobs.foo"].Changes {
		retypeChange(stateType, pathString, ch)
	}
	changes := loaded.Plan["resources.jobs.foo"].Changes
	assert.True(t, structdiff.IsEqual(9007199254740993, changes["timeout_seconds"].Old))
	assert.False(t, structdiff.IsEqual(9007199254740992, changes["timeout_seconds"].Old))
	assert.True(t, structdiff.IsEqual(9007199254740993, changes["timeout_seconds"].Remote))
	assert.True(t, structdiff.IsEqual(jobs.JobEmailNotifications{OnStart: []string{"a"}}, changes["email_notifications"].Old))
	assert.Equal(t, "saved", changes["description"].Old)
	assert.Nil(t, changes["timeout_seconds"].New)
}

// The root change of a resource with an embedded slice holds the state in old but only the
// slice in new (see permission_level_migration). Loading such a plan must not fail.
func TestRetypeChangeEmbeddedSliceRoot(t *testing.T) {
	stateType := reflect.TypeFor[*dresources.PermissionsState]()
	ch := &deployplan.ChangeDesc{
		Action: deployplan.Update,
		Old:    map[string]any{"object_id": "/jobs/123", "__embed__": []any{map[string]any{"level": "CAN_VIEW", "group_name": "viewers"}}},
		New:    []any{map[string]any{"level": "CAN_VIEW", "group_name": "viewers"}},
	}
	retypeChange(stateType, "", ch)
	assert.Equal(t, dresources.PermissionsState{ObjectID: "/jobs/123", EmbeddedSlice: []dresources.StatePermission{{Level: "CAN_VIEW", GroupName: "viewers"}}}, ch.Old)
	assert.Equal(t, []any{map[string]any{"level": "CAN_VIEW", "group_name": "viewers"}}, ch.New)
}

// A plan saved by another CLI version can name a field this version's state type does not have,
// here a permissions path from before the list moved under __embed__. Its values stay as decoded.
func TestRetypeChangeUnknownPath(t *testing.T) {
	stateType := reflect.TypeFor[*dresources.PermissionsState]()
	ch := &deployplan.ChangeDesc{Action: deployplan.Update, Old: "CAN_VIEW", New: "CAN_MANAGE"}
	retypeChange(stateType, "permissions[user_name='x'].permission_level", ch)
	assert.Equal(t, "CAN_VIEW", ch.Old)
	assert.Equal(t, "CAN_MANAGE", ch.New)
}
