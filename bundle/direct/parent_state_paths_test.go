package direct

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/bundle/direct/dstate"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/cli/libs/structs/structvar"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/experimental/mocks"
	"github.com/databricks/databricks-sdk-go/service/bundledeployments"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

type moveCallbacks struct {
	mutex  sync.Mutex
	events []string
	fail   string
}

func (callbacks *moveCallbacks) call(name string) error {
	callbacks.mutex.Lock()
	defer callbacks.mutex.Unlock()
	callbacks.events = append(callbacks.events, name)
	if callbacks.fail == name {
		return errors.New("injected " + name)
	}
	return nil
}

type moveModelResource struct{ callbacks *moveCallbacks }

func (resource *moveModelResource) New(_ *databricks.WorkspaceClient) *moveModelResource {
	return resource
}

func (*moveModelResource) PrepareState(state *catalog.CreateRegisteredModelRequest) *catalog.CreateRegisteredModelRequest {
	return state
}

func (*moveModelResource) IDFromState(state *catalog.CreateRegisteredModelRequest) string {
	return state.CatalogName + "." + state.SchemaName + "." + state.Name
}

func (*moveModelResource) DoUpdateWithID(_ context.Context, _ string, state *catalog.CreateRegisteredModelRequest, _ *deployplan.PlanEntry) (string, *catalog.CreateRegisteredModelRequest, error) {
	return state.CatalogName + "." + state.SchemaName + "." + state.Name, state, nil
}

func (*moveModelResource) DoRead(_ context.Context, id string) (*catalog.CreateRegisteredModelRequest, error) {
	if id == "main.new.model" {
		return &catalog.CreateRegisteredModelRequest{CatalogName: "main", SchemaName: "new", Name: "model", Comment: "opaque-token+/="}, nil
	}
	return &catalog.CreateRegisteredModelRequest{CatalogName: "main", SchemaName: "old", Name: "model"}, nil
}

func (resource *moveModelResource) DoDelete(_ context.Context, _ string, _ *catalog.CreateRegisteredModelRequest) error {
	return resource.callbacks.call("child-delete")
}

func (resource *moveModelResource) WaitAfterDelete(_ context.Context, _ string) error {
	return resource.callbacks.call("child-delete-wait")
}

func (resource *moveModelResource) DoCreate(_ context.Context, state *catalog.CreateRegisteredModelRequest) (string, *catalog.CreateRegisteredModelRequest, error) {
	if err := resource.callbacks.call("child-create"); err != nil {
		return "", nil, err
	}
	return "main.new.model", state, nil
}

func (resource *moveModelResource) WaitAfterCreate(_ context.Context, _ string, state *catalog.CreateRegisteredModelRequest) (*catalog.CreateRegisteredModelRequest, error) {
	if err := resource.callbacks.call("child-create-wait"); err != nil {
		return nil, err
	}
	return state, nil
}

type moveSchemaResource struct{ callbacks *moveCallbacks }

func (resource *moveSchemaResource) New(_ *databricks.WorkspaceClient) *moveSchemaResource {
	return resource
}

func (*moveSchemaResource) PrepareState(state *dresources.SchemaState) *dresources.SchemaState {
	return state
}

func (*moveSchemaResource) IDFromState(state *dresources.SchemaState) string {
	return state.CatalogName + "." + state.Name
}

func (*moveSchemaResource) DoUpdateWithID(_ context.Context, _ string, state *dresources.SchemaState, _ *deployplan.PlanEntry) (string, *dresources.SchemaState, error) {
	return state.CatalogName + "." + state.Name, state, nil
}

func (*moveSchemaResource) DoRead(_ context.Context, id string) (*dresources.SchemaState, error) {
	state := &dresources.SchemaState{}
	state.CatalogName = "main"
	if id == "main.old" {
		state.Name = "old"
	} else {
		state.Name = "new"
	}
	return state, nil
}

func (*moveSchemaResource) DoCreate(_ context.Context, state *dresources.SchemaState) (string, *dresources.SchemaState, error) {
	return "main." + state.Name, state, nil
}

func (resource *moveSchemaResource) DoDelete(_ context.Context, _ string, _ *dresources.SchemaState) error {
	return resource.callbacks.call("parent-delete")
}

func TestFormerParentApplyFailureBoundaries(test *testing.T) {
	for _, testCase := range []struct {
		name       string
		fail       string
		wantChild  string
		wantParent bool
	}{
		{
			name:      "delete failure",
			fail:      "child-delete",
			wantChild: "main.old.model",
		},
		{
			name: "delete wait failure",
			fail: "child-delete-wait",
		},
		{
			name: "create failure",
			fail: "child-create",
		},
		{
			name:      "create wait failure",
			fail:      "child-create-wait",
			wantChild: "main.new.model",
		},
		{
			name:       "parent failure after move",
			fail:       "parent-delete",
			wantChild:  "main.new.model",
			wantParent: true,
		},
		{
			name:       "successful move",
			wantChild:  "main.new.model",
			wantParent: true,
		},
	} {
		for _, history := range []bool{false, true} {
			test.Run(testCase.name+"/history="+map[bool]string{false: "file", true: "dms"}[history], func(test *testing.T) {
				callbacks := &moveCallbacks{fail: testCase.fail}
				client := mocks.NewMockWorkspaceClient(test)
				ctx := cmdctx.SetWorkspaceClient(cmdio.InContext(logdiag.InitContext(test.Context()), cmdio.NewTestIO(nil, io.Discard, io.Discard)), client.WorkspaceClient)
				modelAdapter, err := dresources.NewAdapter(&moveModelResource{callbacks: callbacks}, "registered_models", client.WorkspaceClient)
				require.NoError(test, err)
				schemaAdapter, err := dresources.NewAdapter(&moveSchemaResource{callbacks: callbacks}, "schemas", client.WorkspaceClient)
				require.NoError(test, err)
				deployment := &DeploymentBundle{Adapters: map[string]*dresources.Adapter{"registered_models": modelAdapter, "schemas": schemaAdapter}}
				oldParent, newParent, child := "resources.schemas.old", "resources.schemas.new", "resources.registered_models.model"
				data := dstate.NewDatabase("retained-lineage", 7)
				if history {
					data.Features = map[string]struct{}{dstate.FeatureDeploymentHistory: {}}
				}
				data.State[oldParent] = dstate.ResourceEntry{ID: "main.old", State: json.RawMessage(`{"catalog_name":"main","name":"old"}`)}
				data.State[newParent] = dstate.ResourceEntry{ID: "main.new", State: json.RawMessage(`{"catalog_name":"main","name":"new"}`)}
				data.State[child] = dstate.ResourceEntry{ID: "main.old.model", State: json.RawMessage(`{"catalog_name":"main","schema_name":"old","name":"model","comment":"original"}`)}
				data.State["resources.dashboards.untouched"] = dstate.ResourceEntry{ID: "dashboard-id", State: json.RawMessage(`{"etag":"opaque+/=\u003cvalue\u003e","display_name":"unchanged"}`)}
				path := filepath.Join(test.TempDir(), "resources.json")
				deployment.StateDB.OpenWithData(path, data)
				if !history {
					require.NoError(test, deployment.StateDB.Persist())
				}
				require.NoError(test, deployment.StateDB.UpgradeToWrite())
				var records []bundledeployments.UpdateOperationRequest
				var recordsMutex sync.Mutex
				if history {
					client.GetMockBundleDeploymentsAPI().EXPECT().UpdateOperation(mock.Anything, mock.Anything).Run(func(_ context.Context, request bundledeployments.UpdateOperationRequest) {
						recordsMutex.Lock()
						records = append(records, request)
						recordsMutex.Unlock()
					}).Return(&bundledeployments.Operation{SequenceId: 1}, nil).Maybe()
					deployment.StateDB.InitializeOperationBuffer(ctx, "deployment", 8, 3)
				}
				desired := &catalog.CreateRegisteredModelRequest{CatalogName: "main", SchemaName: "new", Name: "model", Comment: "opaque-token+/="}
				newState, err := structvar.NewStructVar(desired, nil).ToJSON()
				require.NoError(test, err)
				ordinary := deployplan.DependsOnEntry{Node: newParent, Label: "parent:schema_name"}
				former := deployplan.DependsOnEntry{Node: oldParent, Label: "parent:schema_name", Kind: deployplan.FormerParentDependencyKind}
				plan := deployplan.NewPlanDirect()
				plan.PlanVersion = 3
				plan.Plan[oldParent] = &deployplan.PlanEntry{Action: deployplan.Delete}
				plan.Plan[newParent] = &deployplan.PlanEntry{Action: deployplan.Skip}
				plan.Plan[child] = &deployplan.PlanEntry{Action: deployplan.Recreate, NewState: newState, DependsOn: []deployplan.DependsOnEntry{ordinary, former}}
				deployment.Plan = plan
				deployment.StateCache.Store(child, structvar.NewStructVar(desired, nil))
				deployment.Apply(ctx, client.WorkspaceClient, plan, "test@example.test", false)
				assert.Equal(test, testCase.fail != "", logdiag.HasError(ctx))
				assert.Equal(test, testCase.wantChild, deployment.StateDB.GetResourceID(child))
				assert.Equal(test, testCase.wantParent, slices.Contains(callbacks.events, "parent-delete"))
				assert.Equal(test, deployplan.FormerParentDependencyKind, plan.Plan[child].DependsOn[1].Kind)
				if testCase.wantParent {
					assert.Less(test, slices.Index(callbacks.events, "child-create-wait"), slices.Index(callbacks.events, "parent-delete"))
				}
				if !history {
					wal, err := os.ReadFile(path + ".wal")
					require.NoError(test, err)
					assert.NotContains(test, string(wal), "former_parent")
					if testCase.wantChild == "main.new.model" {
						assert.Contains(test, string(wal), "opaque-token+/=")
						assert.Contains(test, string(wal), "resources.schemas.new")
					}
				}
				_, err = deployment.StateDB.Finalize(ctx)
				require.NoError(test, err)
				if history {
					recordsMutex.Lock()
					require.NotEmpty(test, records)
					foundChild := false
					for _, record := range records {
						assert.NotContains(test, record.Operation.State, "former_parent")
						if record.Operation.State != "" && record.Operation.ResourceId == "main.new.model" {
							foundChild = true
							assert.Contains(test, record.Operation.State, "resources.schemas.new")
							assert.Contains(test, record.Operation.State, "opaque-token+/=")
						}
					}
					if testCase.wantChild == "main.new.model" {
						assert.True(test, foundChild)
					}
					recordsMutex.Unlock()
				} else {
					stored, err := os.ReadFile(path)
					require.NoError(test, err)
					assert.NotContains(test, string(stored), "former_parent")
					assert.Contains(test, string(stored), "retained-lineage")
					var reopened dstate.DeploymentState
					require.NoError(test, reopened.Open(ctx, path, dstate.ReadingFile, dstate.WithRecovery(true), dstate.OpenDmsArgs{}))
					assert.Equal(test, testCase.wantChild, reopened.GetResourceID(child))
					assert.Equal(test, "retained-lineage", reopened.Data.Lineage)
					if testCase.fail == "child-delete" {
						assert.Equal(test, 7, reopened.Data.Serial)
					} else {
						assert.Equal(test, 8, reopened.Data.Serial)
					}
					assert.Empty(test, reopened.Data.Features)
					untouched := reopened.Data.State["resources.dashboards.untouched"]
					assert.Equal(test, "dashboard-id", untouched.ID)
					assert.JSONEq(test, `{"etag":"opaque+/=\u003cvalue\u003e","display_name":"unchanged"}`, string(untouched.State))
					assert.Equal(test, "opaque+/=<value>", dstate.ExportStateFromData(reopened.Data)["resources.dashboards.untouched"].ETag)
					if testCase.wantChild == "main.new.model" {
						entry := reopened.Data.State[child]
						assert.Equal(test, []deployplan.DependsOnEntry{ordinary}, entry.DependsOn)
						assert.Contains(test, string(entry.State), "opaque-token+/=")
					}
					_, err = reopened.Finalize(ctx)
					require.NoError(test, err)
				}
			})
		}
	}
}

func TestFormerParentStateOnlyAndIntermediateRename(test *testing.T) {
	for _, operation := range []string{"record", "rekey", "intermediate"} {
		for _, history := range []bool{false, true} {
			test.Run(operation+map[bool]string{false: "/file", true: "/dms"}[history], func(test *testing.T) {
				client := mocks.NewMockWorkspaceClient(test)
				adapter, err := dresources.NewAdapter(&moveModelResource{callbacks: &moveCallbacks{}}, "registered_models", client.WorkspaceClient)
				require.NoError(test, err)
				key := "resources.registered_models.model"
				ordinary := deployplan.DependsOnEntry{Node: "resources.schemas.new", Label: "parent:schema_name"}
				former := deployplan.DependsOnEntry{Node: "resources.schemas.old", Label: "parent:schema_name", Kind: deployplan.FormerParentDependencyKind}
				plan := &deployplan.PlanEntry{DependsOn: []deployplan.DependsOnEntry{ordinary, former}, Changes: deployplan.Changes{"schema_name": {Action: deployplan.UpdateWithID, Reason: deployplan.ReasonParentRenamed}}}
				unit := &DeploymentUnit{ResourceKey: key, Adapter: adapter, DependsOn: deployplan.PersistentDependencies(plan.DependsOn)}
				data := dstate.NewDatabase("retained-lineage", 7)
				if history {
					data.Features = map[string]struct{}{dstate.FeatureDeploymentHistory: {}}
				}
				data.State[key] = dstate.ResourceEntry{ID: "main.old.model", State: json.RawMessage(`{"catalog_name":"main","schema_name":"old","name":"model","comment":"original"}`)}
				path := filepath.Join(test.TempDir(), "resources.json")
				var db dstate.DeploymentState
				db.OpenWithData(path, data)
				if !history {
					require.NoError(test, db.Persist())
				}
				require.NoError(test, db.UpgradeToWrite())
				var records []bundledeployments.UpdateOperationRequest
				var recordsMutex sync.Mutex
				ctx := cmdctx.SetWorkspaceClient(test.Context(), client.WorkspaceClient)
				if history {
					client.GetMockBundleDeploymentsAPI().EXPECT().UpdateOperation(mock.Anything, mock.Anything).Run(func(_ context.Context, request bundledeployments.UpdateOperationRequest) {
						recordsMutex.Lock()
						records = append(records, request)
						recordsMutex.Unlock()
					}).Return(&bundledeployments.Operation{SequenceId: 1}, nil).Maybe()
					db.InitializeOperationBuffer(ctx, "deployment", 8, 3)
				}
				desired := &catalog.CreateRegisteredModelRequest{CatalogName: "main", SchemaName: "new", Name: "model", Comment: "new-payload"}
				switch operation {
				case "record":
					err = unit.RecordState(test.Context(), &db, "main.new.model", desired, plan)
				case "rekey":
					err = unit.Rekey(test.Context(), &db, "main.old.model", desired, plan)
				case "intermediate":
					var id string
					id, err = unit.followParentRename(test.Context(), &db, "main.old.model", desired, plan)
					assert.Equal(test, "main.new.model", id)
				}
				require.NoError(test, err)
				if !history {
					wal, err := os.ReadFile(path + ".wal")
					require.NoError(test, err)
					assert.NotContains(test, string(wal), "former_parent")
					assert.Contains(test, string(wal), "resources.schemas.new")
				}
				_, err = db.Finalize(ctx)
				require.NoError(test, err)
				if history {
					recordsMutex.Lock()
					require.Len(test, records, 1)
					assert.Equal(test, "main.new.model", records[0].Operation.ResourceId)
					payload := records[0].Operation.State
					assert.NotContains(test, payload, "former_parent")
					assert.Contains(test, payload, "resources.schemas.new")
					var recorded dstate.RecordedState
					require.NoError(test, json.Unmarshal([]byte(payload), &recorded))
					assert.Equal(test, []deployplan.DependsOnEntry{ordinary}, recorded.DependsOn)
					if operation == "intermediate" {
						assert.Contains(test, payload, "original")
					} else {
						assert.Contains(test, payload, "new-payload")
					}
					recordsMutex.Unlock()
					stored, err := os.ReadFile(path)
					require.NoError(test, err)
					assert.Contains(test, string(stored), "retained-lineage")
					assert.Contains(test, string(stored), dstate.FeatureDeploymentHistory)
					var header dstate.Database
					require.NoError(test, json.Unmarshal(stored, &header))
					assert.Equal(test, 8, header.Serial)
					assert.Empty(test, header.State)
					assert.Equal(test, map[string]struct{}{dstate.FeatureDeploymentHistory: {}}, header.Features)
					return
				}
				var reopened dstate.DeploymentState
				require.NoError(test, reopened.Open(test.Context(), path, dstate.ReadingFile, dstate.WithRecovery(true), dstate.OpenDmsArgs{}))
				entry := reopened.Data.State[key]
				assert.Equal(test, "main.new.model", entry.ID)
				assert.Equal(test, []deployplan.DependsOnEntry{ordinary}, entry.DependsOn)
				assert.Equal(test, "retained-lineage", reopened.Data.Lineage)
				if operation == "intermediate" {
					assert.Contains(test, string(entry.State), "original")
				} else {
					assert.Contains(test, string(entry.State), "new-payload")
				}
				assert.Equal(test, deployplan.FormerParentDependencyKind, plan.DependsOn[1].Kind)
				_, err = reopened.Finalize(test.Context())
				require.NoError(test, err)
			})
		}
	}
}
