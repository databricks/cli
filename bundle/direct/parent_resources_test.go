package direct

import (
	"encoding/json"
	"testing"

	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/bundle/direct/dstate"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParentDependenciesFromRecordedIdentity(t *testing.T) {
	const schema = "resources.schemas.parent"
	const endpoint = "resources.vector_search_endpoints.parent"
	const model = "resources.registered_models.child"
	const index = "resources.vector_search_indexes.child"
	const external = "resources.registered_models.external"
	const removed = "resources.volumes.removed"
	const unrelated = "resources.jobs.unrelated"
	plan := deployplan.NewPlanDirect()
	db := &dstate.Database{State: map[string]dstate.ResourceEntry{
		schema:    {ID: "main.parent", State: json.RawMessage(`{"catalog_name":"main","name":"parent"}`)},
		endpoint:  {ID: "endpoint", State: json.RawMessage(`{"name":"endpoint"}`)},
		model:     {ID: "main.parent.model", State: json.RawMessage(`{"catalog_name":"main","schema_name":"parent","name":"model"}`)},
		index:     {ID: "main.parent.index", State: json.RawMessage(`{"name":"main.parent.index","endpoint_name":"endpoint"}`)},
		external:  {ID: "other.parent.model", State: json.RawMessage(`{"catalog_name":"other","schema_name":"parent","name":"model"}`)},
		removed:   {ID: "main.parent.volume", State: json.RawMessage(`{"catalog_name":"main","schema_name":"parent","name":"volume"}`)},
		unrelated: {ID: "main.parent", State: json.RawMessage(`{}`)},
	}}
	for key := range db.State {
		plan.Plan[key] = &deployplan.PlanEntry{}
	}
	plan.Plan[removed].Action = deployplan.Delete
	ordinary := deployplan.DependsOnEntry{Node: unrelated, Label: "${resources.jobs.unrelated.name}"}
	plan.Plan[model].DependsOn = []deployplan.DependsOnEntry{ordinary}
	plan.Plan[external].DependsOn = []deployplan.DependsOnEntry{{Node: schema, Label: "parent:schema_name"}}
	adapters, err := dresources.InitAll(nil)
	require.NoError(t, err)
	bundle := &DeploymentBundle{Adapters: adapters}
	require.NoError(t, addParentDependencies(bundle, plan, db))
	assert.ElementsMatch(t, []deployplan.DependsOnEntry{ordinary, {Node: schema, Label: "parent:schema_name"}}, plan.Plan[model].DependsOn)
	assert.ElementsMatch(t, []deployplan.DependsOnEntry{
		{Node: schema, Label: "parent:name"},
		{Node: endpoint, Label: "parent:endpoint_name"},
	}, plan.Plan[index].DependsOn)
	assert.Equal(t, []deployplan.DependsOnEntry{{Node: schema, Label: "parent:schema_name"}}, plan.Plan[removed].DependsOn)
	assert.Empty(t, plan.Plan[external].DependsOn)
	assert.Empty(t, plan.Plan[unrelated].DependsOn)
	require.NoError(t, addParentDependencies(bundle, plan, db))
	assert.Len(t, plan.Plan[model].DependsOn, 2)
	graph, err := makeGraph(plan)
	require.NoError(t, err)
	assert.NoError(t, graph.DetectCycle())
}

func TestParentRecreates(t *testing.T) {
	for _, action := range []deployplan.ActionType{deployplan.Skip, deployplan.Update, deployplan.UpdateWithID, deployplan.Recreate, deployplan.Create} {
		t.Run(string(action), func(t *testing.T) {
			for _, label := range []string{"parent:schema_name", "${resources.schemas.parent.name}", "depends_on"} {
				t.Run(label, func(t *testing.T) {
					plan := deployplan.NewPlanDirect()
					plan.Plan["resources.schemas.parent"] = &deployplan.PlanEntry{Action: action}
					bundle := &DeploymentBundle{Plan: plan}
					entry := &deployplan.PlanEntry{
						DependsOn: []deployplan.DependsOnEntry{{Node: "resources.schemas.parent", Label: label}},
						Changes:   make(deployplan.Changes),
					}
					state := &catalog.CreateRegisteredModelRequest{CatalogName: "main", SchemaName: "parent", Name: "model"}
					require.NoError(t, addParentRecreates(bundle, entry, state, state, state))
					want := label == "parent:schema_name" && (action == deployplan.Recreate || action == deployplan.Create)
					if want {
						assert.Equal(t, &deployplan.ChangeDesc{Action: deployplan.Recreate, Reason: deployplan.ReasonParentRecreated, Old: "parent", New: "parent", Remote: "parent"}, entry.Changes["schema_name"])
					} else {
						assert.Empty(t, entry.Changes)
					}
				})
			}
		})
	}
}

func TestSelectedChildDoesNotDeleteFormerParent(t *testing.T) {
	const parent = "resources.schemas.parent"
	const child = "resources.registered_models.child"
	plan := deployplan.NewPlanDirect()
	plan.Plan[parent] = &deployplan.PlanEntry{Action: deployplan.Delete}
	plan.Plan[child] = &deployplan.PlanEntry{Action: deployplan.Recreate}
	database := &dstate.Database{State: map[string]dstate.ResourceEntry{
		parent: {ID: "main.parent", State: json.RawMessage(`{"catalog_name":"main","name":"parent"}`)},
		child:  {ID: "main.parent.model", State: json.RawMessage(`{"catalog_name":"main","schema_name":"parent","name":"model"}`)},
	}}
	adapters, err := dresources.InitAll(nil)
	require.NoError(t, err)
	require.NoError(t, addParentDependencies(&DeploymentBundle{Adapters: adapters}, plan, database))
	err = plan.FilterToSelected(t.Context(), []string{"schemas.parent"})
	require.ErrorContains(t, err, "registered_models.child still references it")
	require.NoError(t, plan.FilterToSelected(t.Context(), []string{"registered_models.child"}))
	assert.NotContains(t, plan.Plan, parent)
	assert.Contains(t, plan.Plan, child)
	graph, err := makeGraph(plan)
	require.NoError(t, err)
	assert.NoError(t, graph.DetectCycle())
}

func TestParentRecreatesPreservesExistingRecreateReason(t *testing.T) {
	plan := deployplan.NewPlanDirect()
	plan.Plan["resources.schemas.parent"] = &deployplan.PlanEntry{Action: deployplan.Recreate}
	bundle := &DeploymentBundle{Plan: plan}
	change := &deployplan.ChangeDesc{Action: deployplan.Recreate, Reason: "parent", Old: "before", New: "after"}
	entry := &deployplan.PlanEntry{
		DependsOn: []deployplan.DependsOnEntry{{Node: "resources.schemas.parent", Label: "parent:schema_name"}},
		Changes:   deployplan.Changes{"schema_name": change},
	}
	require.NoError(t, addParentRecreates(bundle, entry, nil, nil, nil))
	assert.Same(t, change, entry.Changes["schema_name"])
}
