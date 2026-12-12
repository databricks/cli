package deployplan

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/libs/structs/structvar"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFormerParentPlanVersions(test *testing.T) {
	plan := NewPlanDirect()
	parent := "resources.schemas.old"
	child := "resources.registered_models.child"
	plan.Plan[parent] = &PlanEntry{Action: Delete}
	plan.Plan[child] = &PlanEntry{Action: Recreate, NewState: &structvar.StructVarJSON{}, DependsOn: []DependsOnEntry{{Node: parent, Label: "parent:schema_name", Kind: FormerParentDependencyKind}}}
	plan.Plan["resources.dashboards.dashboard"] = &PlanEntry{Action: Update, NewState: &structvar.StructVarJSON{Value: json.RawMessage(`{"large":9007199254740993}`)}, RemoteState: map[string]any{"etag": "token+/=unchanged"}}
	plan.SetFreshVersion()
	require.Equal(test, 3, plan.PlanVersion)
	require.NoError(test, plan.ValidateDependencies())
	data, err := json.Marshal(plan)
	require.NoError(test, err)
	path := filepath.Join(test.TempDir(), "plan.json")
	require.NoError(test, os.WriteFile(path, data, 0o600))
	loaded, err := LoadPlanFromFile(path)
	require.NoError(test, err)
	assert.Equal(test, 3, loaded.PlanVersion)
	assert.Equal(test, "token+/=unchanged", loaded.Plan["resources.dashboards.dashboard"].RemoteState.(map[string]any)["etag"])
	assert.Equal(test, `{"large":9007199254740993}`, string(loaded.Plan["resources.dashboards.dashboard"].NewState.Value))
	ordinary := PersistentDependencies(plan.Plan[child].DependsOn)
	assert.Empty(test, ordinary)
	assert.Equal(test, FormerParentDependencyKind, plan.Plan[child].DependsOn[0].Kind)
	plan.Plan[child].DependsOn = nil
	plan.SetFreshVersion()
	assert.Equal(test, 2, plan.PlanVersion)
}

func TestRejectFormerParentInVersionTwo(test *testing.T) {
	plan := NewPlanDirect()
	plan.Plan["resources.schemas.old"] = &PlanEntry{Action: Delete}
	plan.Plan["resources.registered_models.child"] = &PlanEntry{Action: Recreate, NewState: &structvar.StructVarJSON{}, DependsOn: []DependsOnEntry{{Node: "resources.schemas.old", Label: "parent:schema_name", Kind: FormerParentDependencyKind}}}
	assert.Error(test, plan.ValidateDependencies())
}

func TestFormerParentValidation(test *testing.T) {
	for _, testCase := range []struct {
		name   string
		change func(*Plan)
	}{
		{
			name:   "unknown kind",
			change: func(plan *Plan) { plan.Plan["child"].DependsOn[0].Kind = "unknown" },
		},
		{
			name:   "missing parent",
			change: func(plan *Plan) { plan.Plan["child"].DependsOn[0].Node = "missing" },
		},
		{
			name:   "self dependency",
			change: func(plan *Plan) { plan.Plan["child"].DependsOn[0].Node = "child" },
		},
		{
			name:   "missing field",
			change: func(plan *Plan) { plan.Plan["child"].DependsOn[0].Label = "parent:" },
		},
		{
			name:   "invalid child action",
			change: func(plan *Plan) { plan.Plan["child"].Action = Skip },
		},
		{
			name:   "invalid parent action",
			change: func(plan *Plan) { plan.Plan["parent"].Action = Undefined },
		},
		{
			name: "cycle",
			change: func(plan *Plan) {
				plan.Plan["child"].DependsOn = append(plan.Plan["child"].DependsOn, DependsOnEntry{Node: "parent", Label: "ordinary"})
			},
		},
	} {
		test.Run(testCase.name, func(test *testing.T) {
			plan := NewPlanDirect()
			plan.PlanVersion = 3
			plan.Plan["parent"] = &PlanEntry{Action: Delete}
			plan.Plan["child"] = &PlanEntry{Action: Recreate, NewState: &structvar.StructVarJSON{}, DependsOn: []DependsOnEntry{{Node: "parent", Label: "parent:schema_name", Kind: FormerParentDependencyKind}}}
			testCase.change(plan)
			assert.Error(test, plan.ValidateDependencies())
		})
	}
}

func TestOrdinaryUnfamiliarLabelAndV3WithoutFormerEdge(test *testing.T) {
	plan := NewPlanDirect()
	plan.PlanVersion = 3
	plan.Plan["parent"] = &PlanEntry{Action: Skip}
	plan.Plan["child"] = &PlanEntry{Action: Update, DependsOn: []DependsOnEntry{{Node: "parent", Label: "unfamiliar:ordinary"}}}
	require.NoError(test, plan.ValidateDependencies())
	dependencies := PersistentDependencies(plan.Plan["child"].DependsOn)
	dependencies[0].Label = "changed"
	assert.Equal(test, "unfamiliar:ordinary", plan.Plan["child"].DependsOn[0].Label)
	data, err := json.Marshal(plan)
	require.NoError(test, err)
	path := filepath.Join(test.TempDir(), "ordinary-v3.json")
	require.NoError(test, os.WriteFile(path, data, 0o600))
	loaded, err := LoadPlanFromFile(path)
	require.NoError(test, err)
	require.Equal(test, 3, loaded.PlanVersion)
	roundTrip, err := json.Marshal(loaded)
	require.NoError(test, err)
	assert.JSONEq(test, string(data), string(roundTrip))
}
