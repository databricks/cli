package direct

import (
	"encoding/json"
	"strconv"
	"testing"

	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/bundle/direct/dstate"
	"github.com/databricks/cli/libs/structs/structvar"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/databricks/databricks-sdk-go/service/vectorsearch"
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

func TestMovingChildDoesNotSelectFormerParent(test *testing.T) {
	for _, reference := range []bool{false, true} {
		test.Run(strconv.FormatBool(reference), func(test *testing.T) {
			const oldParent = "resources.schemas.old"
			const newParent = "resources.schemas.new"
			const child = "resources.registered_models.child"
			const sibling = "resources.registered_models.sibling"
			plan := deployplan.NewPlanDirect()
			oldSchema := &dresources.SchemaState{}
			oldSchema.CatalogName = "main"
			oldSchema.Name = "old"
			oldState, err := structvar.NewStructVar(oldSchema, nil).ToJSON()
			require.NoError(test, err)
			plan.Plan[oldParent] = &deployplan.PlanEntry{Action: deployplan.Recreate, NewState: oldState, DependsOn: []deployplan.DependsOnEntry{{Node: child, Label: "${resources.registered_models.child.name}"}}}
			plan.Plan[newParent] = &deployplan.PlanEntry{Action: deployplan.Skip}
			state := &catalog.CreateRegisteredModelRequest{CatalogName: "main", SchemaName: "new", Name: "model"}
			var references map[string]string
			if reference {
				references = map[string]string{"schema_name": "${resources.schemas.new.name}"}
			}
			newState, err := structvar.NewStructVar(state, references).ToJSON()
			require.NoError(test, err)
			plan.Plan[child] = &deployplan.PlanEntry{Action: deployplan.Recreate, NewState: newState, DependsOn: []deployplan.DependsOnEntry{{Node: newParent, Label: "${resources.schemas.new.name}"}}}
			plan.Plan[sibling] = &deployplan.PlanEntry{Action: deployplan.Recreate}
			database := &dstate.Database{State: map[string]dstate.ResourceEntry{
				oldParent: {ID: "main.old", State: json.RawMessage(`{"catalog_name":"main","name":"old"}`)},
				newParent: {ID: "main.new", State: json.RawMessage(`{"catalog_name":"main","name":"new"}`)},
				child:     {ID: "main.old.model", State: json.RawMessage(`{"catalog_name":"main","schema_name":"old","name":"model"}`)},
				sibling:   {ID: "main.old.sibling", State: json.RawMessage(`{"catalog_name":"main","schema_name":"old","name":"sibling"}`)},
			}}
			adapters, err := dresources.InitAll(nil)
			require.NoError(test, err)
			require.NoError(test, addParentDependencies(&DeploymentBundle{Adapters: adapters}, plan, database))
			assert.Contains(test, plan.Plan[child].DependsOn, deployplan.DependsOnEntry{Node: oldParent, Label: "parent:schema_name", Kind: deployplan.FormerParentDependencyKind})
			graph, err := makeGraph(plan)
			require.NoError(test, err)
			require.NoError(test, graph.DetectCycle())
			require.NoError(test, plan.FilterToSelected(test.Context(), []string{"registered_models.child"}))
			assert.NotContains(test, plan.Plan, oldParent)
			assert.NotContains(test, plan.Plan, sibling)
			assert.Contains(test, plan.Plan, newParent)
			graph, err = makeGraph(plan)
			require.NoError(test, err)
			assert.NoError(test, graph.DetectCycle())
		})
	}
}

func TestMovingChildDependsOnNewManagedParent(test *testing.T) {
	const oldParent = "resources.schemas.old"
	const newParent = "resources.schemas.new"
	const child = "resources.registered_models.child"
	plan := deployplan.NewPlanDirect()
	oldSchema := &dresources.SchemaState{}
	oldSchema.CatalogName, oldSchema.Name = "main", "old"
	oldJSON, err := structvar.NewStructVar(oldSchema, nil).ToJSON()
	require.NoError(test, err)
	newSchema := &dresources.SchemaState{}
	newSchema.CatalogName, newSchema.Name = "main", "new"
	newJSON, err := structvar.NewStructVar(newSchema, nil).ToJSON()
	require.NoError(test, err)
	model := &catalog.CreateRegisteredModelRequest{CatalogName: "main", SchemaName: "new", Name: "model"}
	modelJSON, err := structvar.NewStructVar(model, nil).ToJSON()
	require.NoError(test, err)
	plan.Plan[oldParent] = &deployplan.PlanEntry{Action: deployplan.Recreate, NewState: oldJSON}
	plan.Plan[newParent] = &deployplan.PlanEntry{Action: deployplan.Create, NewState: newJSON}
	plan.Plan[child] = &deployplan.PlanEntry{Action: deployplan.Recreate, NewState: modelJSON}
	database := &dstate.Database{State: map[string]dstate.ResourceEntry{
		oldParent: {ID: "main.old", State: json.RawMessage(`{"catalog_name":"main","name":"old"}`)},
		child:     {ID: "main.old.model", State: json.RawMessage(`{"catalog_name":"main","schema_name":"old","name":"model"}`)},
	}}
	adapters, err := dresources.InitAll(nil)
	require.NoError(test, err)
	require.NoError(test, addParentDependencies(&DeploymentBundle{Adapters: adapters}, plan, database))
	assert.Contains(test, plan.Plan[child].DependsOn, deployplan.DependsOnEntry{Node: newParent, Label: "parent:schema_name"})
	require.NoError(test, plan.FilterToSelected(test.Context(), []string{"registered_models.child"}))
	assert.Contains(test, plan.Plan, newParent)
	assert.NotContains(test, plan.Plan, oldParent)
}

func TestFormerParentDeletionWaitsForMovingChild(test *testing.T) {
	const parent = "resources.schemas.old"
	const child = "resources.registered_models.child"
	plan := deployplan.NewPlanDirect()
	plan.Plan[parent] = &deployplan.PlanEntry{Action: deployplan.Delete}
	plan.Plan[child] = &deployplan.PlanEntry{Action: deployplan.Recreate, DependsOn: []deployplan.DependsOnEntry{{Node: parent, Label: "parent:schema_name", Kind: deployplan.FormerParentDependencyKind}}}
	err := plan.FilterToSelected(test.Context(), []string{"schemas.old"})
	require.ErrorContains(test, err, "registered_models.child is still deployed in it; also select registered_models.child to move it")
	graph, err := makeGraph(plan)
	require.NoError(test, err)
	require.NoError(test, graph.DetectCycle())
	var order []string
	graph.Run(1, func(key string, failedDependency *string) bool {
		require.Nil(test, failedDependency)
		order = append(order, key)
		return true
	})
	assert.Equal(test, []string{child, parent}, order)
	require.NoError(test, plan.FilterToSelected(test.Context(), []string{"schemas.old", "registered_models.child"}))
	assert.Contains(test, plan.Plan, child)
	assert.Contains(test, plan.Plan, parent)
}

func TestIndexMovesToNewEndpoint(test *testing.T) {
	const oldParent = "resources.vector_search_endpoints.old"
	const newParent = "resources.vector_search_endpoints.new"
	const child = "resources.vector_search_indexes.child"
	plan := deployplan.NewPlanDirect()
	plan.Plan[oldParent] = &deployplan.PlanEntry{Action: deployplan.Recreate}
	newEndpoint, err := structvar.NewStructVar(&vectorsearch.CreateEndpoint{Name: "new-endpoint"}, nil).ToJSON()
	require.NoError(test, err)
	plan.Plan[newParent] = &deployplan.PlanEntry{Action: deployplan.Create, NewState: newEndpoint}
	indexState := &dresources.VectorSearchIndexState{}
	indexState.Name = "main.default.index"
	newIndex, err := structvar.NewStructVar(indexState, map[string]string{"endpoint_name": "${resources.vector_search_endpoints.new.name}"}).ToJSON()
	require.NoError(test, err)
	plan.Plan[child] = &deployplan.PlanEntry{Action: deployplan.Recreate, NewState: newIndex, DependsOn: []deployplan.DependsOnEntry{{Node: newParent, Label: "${resources.vector_search_endpoints.new.name}"}}}
	database := &dstate.Database{State: map[string]dstate.ResourceEntry{
		oldParent: {ID: "old-endpoint", State: json.RawMessage(`{"name":"old-endpoint"}`)},
		child:     {ID: "main.default.index", State: json.RawMessage(`{"name":"main.default.index","endpoint_name":"old-endpoint"}`)},
	}}
	adapters, err := dresources.InitAll(nil)
	require.NoError(test, err)
	require.NoError(test, addParentDependencies(&DeploymentBundle{Adapters: adapters}, plan, database))
	assert.Contains(test, plan.Plan[child].DependsOn, deployplan.DependsOnEntry{Node: oldParent, Label: "parent:endpoint_name", Kind: deployplan.FormerParentDependencyKind})
	require.NoError(test, plan.FilterToSelected(test.Context(), []string{"vector_search_indexes.child"}))
	assert.NotContains(test, plan.Plan, oldParent)
	assert.Contains(test, plan.Plan, newParent)
}

func TestDesiredParentIdentityKeepsRenamedParent(test *testing.T) {
	const parent = "resources.schemas.parent"
	schema := &dresources.SchemaState{}
	schema.CatalogName = "main"
	schema.Name = "renamed"
	newState, err := structvar.NewStructVar(schema, nil).ToJSON()
	require.NoError(test, err)
	plan := deployplan.NewPlanDirect()
	plan.Plan[parent] = &deployplan.PlanEntry{NewState: newState}
	adapters, err := dresources.InitAll(nil)
	require.NoError(test, err)
	deployment := &DeploymentBundle{Adapters: adapters}
	rule := dresources.ParentResourceRule{IDPrefix: true}
	moving, err := parentIdentityChanged(deployment, plan, rule, parent, "main.old", "main.renamed")
	require.NoError(test, err)
	assert.False(test, moving)
	moving, err = parentIdentityChanged(deployment, plan, rule, parent, "main.old", "main.other")
	require.NoError(test, err)
	assert.True(test, moving)
}

func TestParentIdentityCaseRules(test *testing.T) {
	rule := dresources.ParentResourceRule{IDPrefix: true}
	assert.True(test, parentIDsEqual(rule, "main.MySchema", "main.myschema"))
	assert.False(test, parentIDsEqual(dresources.ParentResourceRule{}, "Endpoint", "endpoint"))
	plan := deployplan.NewPlanDirect()
	parent := "resources.schemas.parent"
	index := "resources.vector_search_indexes.index"
	plan.Plan[parent] = &deployplan.PlanEntry{}
	plan.Plan[index] = &deployplan.PlanEntry{}
	database := &dstate.Database{State: map[string]dstate.ResourceEntry{
		parent: {ID: "main.myschema", State: json.RawMessage(`{"catalog_name":"main","name":"myschema"}`)},
		index:  {ID: "main.MySchema.idx", State: json.RawMessage(`{"name":"main.MySchema.idx","endpoint_name":"Endpoint"}`)},
	}}
	adapters, err := dresources.InitAll(nil)
	require.NoError(test, err)
	require.NoError(test, addParentDependencies(&DeploymentBundle{Adapters: adapters}, plan, database))
	assert.Contains(test, plan.Plan[index].DependsOn, deployplan.DependsOnEntry{Node: parent, Label: "parent:name"})
}

func TestMovedVolumeDropsFormerParent(test *testing.T) {
	adapters, err := dresources.InitAll(nil)
	require.NoError(test, err)
	entry := &deployplan.PlanEntry{
		ID: "main.new.volume",
		DependsOn: []deployplan.DependsOnEntry{{
			Node:  "resources.schemas.old",
			Label: "parent:schema_name",
			Kind:  deployplan.FormerParentDependencyKind,
		}},
	}
	state := &dresources.VolumeState{}
	state.CatalogName = "main"
	state.SchemaName = "old"
	state.Name = "volume"
	require.NoError(test, removeMovedFormerParents(adapters["volumes"], entry, "main.old.volume", state))
	assert.Empty(test, entry.DependsOn)
}

func TestFormerParentReconstructedFromPersistedIdentity(test *testing.T) {
	parent := "resources.schemas.old"
	child := "resources.registered_models.child"
	adapters, err := dresources.InitAll(nil)
	require.NoError(test, err)
	deployment := &DeploymentBundle{Adapters: adapters}
	for _, testCase := range []struct {
		name        string
		storedID    string
		storedState string
		wantFormer  bool
	}{
		{
			name:        "before successful move",
			storedID:    "main.old.model",
			storedState: `{"catalog_name":"main","schema_name":"old","name":"model"}`,
			wantFormer:  true,
		},
		{
			name:        "after successful move",
			storedID:    "main.new.model",
			storedState: `{"catalog_name":"main","schema_name":"new","name":"model"}`,
		},
	} {
		test.Run(testCase.name, func(test *testing.T) {
			plan := deployplan.NewPlanDirect()
			parentState := &dresources.SchemaState{}
			parentState.CatalogName = "main"
			parentState.Name = "old"
			parentJSON, err := structvar.NewStructVar(parentState, nil).ToJSON()
			require.NoError(test, err)
			plan.Plan[parent] = &deployplan.PlanEntry{Action: deployplan.Recreate, NewState: parentJSON}
			desired := &catalog.CreateRegisteredModelRequest{CatalogName: "main", SchemaName: "new", Name: "model"}
			desiredJSON, err := structvar.NewStructVar(desired, nil).ToJSON()
			require.NoError(test, err)
			plan.Plan[child] = &deployplan.PlanEntry{Action: deployplan.Recreate, NewState: desiredJSON}
			database := &dstate.Database{State: map[string]dstate.ResourceEntry{
				parent: {ID: "main.old", State: json.RawMessage(`{"catalog_name":"main","name":"old"}`)},
				child:  {ID: testCase.storedID, State: json.RawMessage(testCase.storedState)},
			}}
			require.NoError(test, addParentDependencies(deployment, plan, database))
			found := false
			for _, dependency := range plan.Plan[child].DependsOn {
				found = found || dependency.Kind == deployplan.FormerParentDependencyKind
			}
			assert.Equal(test, testCase.wantFormer, found)
		})
	}
}

func TestFormerParentRejectsMismatchedIdentity(test *testing.T) {
	parent := "resources.schemas.old"
	child := "resources.registered_models.child"
	adapters, err := dresources.InitAll(nil)
	require.NoError(test, err)
	deployment := &DeploymentBundle{Adapters: adapters}
	data := dstate.NewDatabase("lineage", 1)
	data.State[parent] = dstate.ResourceEntry{ID: "main.old", State: json.RawMessage(`{"catalog_name":"main","name":"old"}`)}
	data.State[child] = dstate.ResourceEntry{ID: "main.other.model", State: json.RawMessage(`{"catalog_name":"main","schema_name":"other","name":"model"}`)}
	deployment.StateDB.OpenWithData("state.json", data)
	plan := deployplan.NewPlanDirect()
	plan.PlanVersion = 3
	plan.Plan[parent] = &deployplan.PlanEntry{Action: deployplan.Delete}
	desired := &catalog.CreateRegisteredModelRequest{CatalogName: "main", SchemaName: "new", Name: "model"}
	desiredJSON, err := structvar.NewStructVar(desired, nil).ToJSON()
	require.NoError(test, err)
	plan.Plan[child] = &deployplan.PlanEntry{Action: deployplan.Recreate, NewState: desiredJSON, DependsOn: []deployplan.DependsOnEntry{{Node: parent, Label: "parent:schema_name", Kind: deployplan.FormerParentDependencyKind}}}
	require.NoError(test, plan.ValidateDependencies())
	require.ErrorContains(test, ValidateFormerParents(test.Context(), deployment, nil, plan), "does not match recorded and desired identities")
}

func TestFormerParentRejectsWrongRuleAndPlannedID(test *testing.T) {
	for _, tc := range []struct{ name, parent, label, plannedID, parentID string }{
		{
			name:     "wrong field",
			parent:   "resources.schemas.old",
			label:    "parent:catalog_name",
			parentID: "main.old",
		},
		{
			name:     "wrong resource type",
			parent:   "resources.catalogs.old",
			label:    "parent:schema_name",
			parentID: "main.old",
		},
		{
			name:      "wrong planned identity",
			parent:    "resources.schemas.old",
			label:     "parent:schema_name",
			plannedID: "main.other.model",
			parentID:  "main.old",
		},
	} {
		test.Run(tc.name, func(test *testing.T) {
			adapters, err := dresources.InitAll(nil)
			require.NoError(test, err)
			deployment := &DeploymentBundle{Adapters: adapters}
			data := dstate.NewDatabase("lineage", 1)
			data.State[tc.parent] = dstate.ResourceEntry{ID: tc.parentID, State: json.RawMessage(`{"catalog_name":"main","name":"old"}`)}
			child := "resources.registered_models.child"
			data.State[child] = dstate.ResourceEntry{ID: "main.old.model", State: json.RawMessage(`{"catalog_name":"main","schema_name":"old","name":"model"}`)}
			deployment.StateDB.OpenWithData("state.json", data)
			desired := &catalog.CreateRegisteredModelRequest{CatalogName: "main", SchemaName: "new", Name: "model"}
			state, err := structvar.NewStructVar(desired, nil).ToJSON()
			require.NoError(test, err)
			plan := deployplan.NewPlanDirect()
			plan.PlanVersion = 3
			plan.Plan[tc.parent] = &deployplan.PlanEntry{Action: deployplan.Delete}
			plan.Plan[child] = &deployplan.PlanEntry{Action: deployplan.Recreate, ID: tc.plannedID, NewState: state, DependsOn: []deployplan.DependsOnEntry{{Node: tc.parent, Label: tc.label, Kind: deployplan.FormerParentDependencyKind}}}
			require.Error(test, ValidateFormerParents(test.Context(), deployment, nil, plan))
		})
	}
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
