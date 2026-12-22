package direct

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/bundle/direct/dstate"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/dms"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/cli/libs/structs/structvar"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/experimental/mocks"
	"github.com/databricks/databricks-sdk-go/service/bundledeployments"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

type remappedLateIDResource struct{ lateIDResource }

func (resource *remappedLateIDResource) New(_ *databricks.WorkspaceClient) any {
	return resource
}

func (*remappedLateIDResource) RemapState(state *emptyIDState) *emptyIDState {
	return state
}

func TestApplySnapshotFailureWarnsWithoutObscuringOriginalError(t *testing.T) {
	client := mocks.NewMockWorkspaceClient(t)
	ctx := cmdctx.SetWorkspaceClient(logdiag.InitContext(t.Context()), client.WorkspaceClient)
	logdiag.SetCollect(ctx, true)
	adapter, err := dresources.NewAdapter(&lateIDResource{updateError: errors.New("original update failure")}, "fake", client.WorkspaceClient)
	require.NoError(t, err)
	deployment := &DeploymentBundle{Adapters: map[string]*dresources.Adapter{"fakes": adapter}}
	db := &deployment.StateDB
	require.NoError(t, db.Open(ctx, filepath.Join(t.TempDir(), "resources.json"), dstate.WritingDeploymentHistoryOnly, dstate.WithRecovery(true), dstate.OpenDmsArgs{}))
	db.InitializeOperationBuffer(ctx, "deployment", 1, 1)
	var recorded bundledeployments.UpdateOperationRequest
	client.GetMockBundleDeploymentsAPI().EXPECT().UpdateOperation(mock.Anything, mock.Anything).
		Run(func(_ context.Context, request bundledeployments.UpdateOperationRequest) { recorded = request }).
		Return(&bundledeployments.Operation{SequenceId: 1, Status: bundledeployments.OperationStatusOperationStatusFailed}, nil).Once()
	resourceKey := "resources.fakes.foo"
	plan := deployplan.NewPlanDirect()
	plan.Plan[resourceKey] = &deployplan.PlanEntry{
		Action:      deployplan.Update,
		ID:          "remote-id",
		Import:      true,
		RemoteState: make(chan string),
	}
	deployment.StateCache.Store(resourceKey, &structvar.StructVar{Value: &emptyIDState{Name: "desired name"}})

	deployment.Apply(ctx, client.WorkspaceClient, plan, "deployer@test.test", false)
	_, err = db.Finalize(ctx)
	require.NoError(t, err)

	diagnostics := logdiag.Copy(ctx)
	assert.Equal(t, 1, diagnostics.Errors)
	assert.Equal(t, 1, diagnostics.Warnings)
	assert.Equal(t, "cannot update resources.fakes.foo: updating id=remote-id: original update failure", diagnostics.FirstErrorSummary)
	require.Len(t, diagnostics.Collected, 2)
	assert.Contains(t, diagnostics.Collected[0].Summary, "recording failure: json: unsupported type: chan string")
	assert.Equal(t, "updating id=remote-id: original update failure", recorded.Operation.ErrorMessage)
	assert.ElementsMatch(t, []string{"status", "error_message"}, recorded.UpdateMask.Paths)
}

func TestRecordFailureRecordsOriginalCauseDespiteSnapshotError(t *testing.T) {
	tests := []struct {
		name         string
		resource     any
		resourceType string
		remoteState  any
		wantError    string
		wantState    string
	}{
		{
			name:         "remapping fails",
			resource:     &remappedLateIDResource{},
			resourceType: "fake",
			remoteState:  &dresources.PermissionsState{},
			wantError:    "RemapState: arg 0 type mismatch",
		},
		{
			name:         "compacting fails",
			resource:     &lateIDResource{},
			resourceType: "dashboards",
			remoteState:  &emptyIDState{},
			wantError:    "compacting state",
		},
		{
			name:         "marshaling fails",
			resource:     &lateIDResource{},
			resourceType: "fake",
			remoteState:  make(chan string),
			wantError:    "json: unsupported type: chan string",
		},
		{
			name:         "actual snapshot is retained",
			resource:     &lateIDResource{},
			resourceType: "fake",
			remoteState:  &emptyIDState{Name: "actual remote name"},
			wantState:    `{"state":{"name":"actual remote name"},"adoption_pending":true}`,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			client := mocks.NewMockWorkspaceClient(t)
			ctx := cmdctx.SetWorkspaceClient(t.Context(), client.WorkspaceClient)
			adapter, err := dresources.NewAdapter(test.resource, test.resourceType, client.WorkspaceClient)
			require.NoError(t, err)
			unit := &DeploymentUnit{ResourceKey: "resources.fakes.foo", Adapter: adapter}
			db := &dstate.DeploymentState{}
			require.NoError(t, db.Open(ctx, filepath.Join(t.TempDir(), "resources.json"), dstate.WritingDeploymentHistoryOnly, dstate.WithRecovery(true), dstate.OpenDmsArgs{}))
			db.InitializeOperationBuffer(ctx, "deployment", 1, 1)
			var recorded bundledeployments.UpdateOperationRequest
			client.GetMockBundleDeploymentsAPI().EXPECT().UpdateOperation(mock.Anything, mock.Anything).
				Run(func(_ context.Context, request bundledeployments.UpdateOperationRequest) { recorded = request }).
				Return(&bundledeployments.Operation{SequenceId: 1, Status: bundledeployments.OperationStatusOperationStatusFailed}, nil).Once()
			client.GetMockBundleDeploymentsAPI().EXPECT().CompleteVersion(ctx, bundledeployments.CompleteVersionRequest{
				Name:             dms.VersionName("deployment", 1),
				CompletionReason: bundledeployments.VersionCompleteVersionCompleteFailure,
			}).Run(func(_ context.Context, _ bundledeployments.CompleteVersionRequest) {
				assert.Equal(t, bundledeployments.OperationStatusOperationStatusFailed, recorded.Operation.Status)
			}).Return(&bundledeployments.Version{}, nil).Once()

			cause := errors.New("original apply failure")
			err = unit.recordFailure(db, &deployplan.PlanEntry{Import: true, ID: "remote-id", RemoteState: test.remoteState}, cause)
			if test.wantError == "" {
				assert.NoError(t, err)
			} else {
				assert.ErrorContains(t, err, test.wantError)
			}
			_, err = db.Finalize(ctx)
			require.NoError(t, err)
			completed, err := db.CompleteVersion(ctx, false)
			require.NoError(t, err)
			assert.False(t, completed)
			assert.Equal(t, dms.OperationName("deployment", 1, unit.ResourceKey), recorded.Name)
			wantOperation := map[string]any{
				"sequence_id":   0,
				"status":        "OPERATION_STATUS_FAILED",
				"error_message": cause.Error(),
			}
			wantMask := []string{"status", "error_message"}
			if test.wantState != "" {
				wantOperation["state"] = test.wantState
				wantOperation["resource_id"] = "remote-id"
				wantMask = append(wantMask, "state", "resource_id")
			}
			assert.ElementsMatch(t, wantMask, recorded.UpdateMask.Paths)
			actualJSON, err := json.Marshal(recorded.Operation)
			require.NoError(t, err)
			wantJSON, err := json.Marshal(wantOperation)
			require.NoError(t, err)
			assert.JSONEq(t, string(wantJSON), string(actualJSON))
			stats := db.OperationBufferStats()
			assert.Equal(t, 1, stats.OperationRecordingSuccessCount)
			assert.Zero(t, stats.OperationRecordingPendingCount)
		})
	}
}

func TestRecordFailureAdoptionProvenance(test *testing.T) {
	for _, testCase := range []struct {
		name       string
		saveActual bool
		shadow     bool
		rejected   bool
		remote     any
		wantState  string
		wantError  string
		wantFence  bool
	}{
		{
			name:      "repeated failure uses the freshest observation",
			remote:    &emptyIDState{Name: "fresh remote observation"},
			wantState: `{"state":{"name":"fresh remote observation"},"adoption_pending":true}`,
			wantFence: true,
		},
		{
			name:      "snapshot error retains the earlier pending observation",
			remote:    make(chan string),
			wantState: `{"state":{"name":"earlier observation"},"adoption_pending":true}`,
			wantError: "json: unsupported type: chan string",
			wantFence: true,
		},
		{
			name:       "successful real write wins over the failure fallback",
			saveActual: true,
			remote:     &emptyIDState{Name: "pre-write observation"},
			wantState:  `{"state":{"name":"actual successful write"}}`,
		},
		{
			name:       "rejected write keeps the fence over the earlier pending observation",
			saveActual: true,
			rejected:   true,
			remote:     &emptyIDState{Name: "pre-write observation"},
			wantState:  `{"state":{"name":"actual successful write"}}`,
			wantFence:  true,
		},
		{
			name:       "shadow buffer keeps the real write instead of the pending fallback",
			saveActual: true,
			shadow:     true,
			remote:     &emptyIDState{Name: "pre-write observation"},
			wantState:  `{"state":{"name":"actual successful write"}}`,
		},
	} {
		test.Run(testCase.name, func(test *testing.T) {
			client := mocks.NewMockWorkspaceClient(test)
			ctx := cmdctx.SetWorkspaceClient(test.Context(), client.WorkspaceClient)
			adapter, err := dresources.NewAdapter(&lateIDResource{}, "fake", client.WorkspaceClient)
			require.NoError(test, err)
			unit := &DeploymentUnit{ResourceKey: "resources.fakes.foo", Adapter: adapter}
			data := dstate.NewDatabase("lineage", 1)
			data.Features = map[string]struct{}{dstate.FeatureDeploymentHistory: {}, dstate.FeatureAdoptionProvenance: {}}
			if testCase.shadow {
				data.Features = map[string]struct{}{dstate.FeatureDeploymentHistoryShadow: {}, dstate.FeatureAdoptionProvenance: {}}
			}
			data.State[unit.ResourceKey] = dstate.ResourceEntry{ID: "remote-id", State: json.RawMessage(`{"name":"earlier observation"}`), AdoptionPending: true}
			db := &dstate.DeploymentState{}
			path := filepath.Join(test.TempDir(), "resources.json")
			db.OpenWithData(path, data)
			require.NoError(test, db.UpgradeToWrite())
			db.InitializeOperationBuffer(ctx, "deployment", 2, 1)
			var recorded bundledeployments.UpdateOperationRequest
			var recordErr error
			if testCase.rejected {
				recordErr = errors.New("operation rejected")
			}
			client.GetMockBundleDeploymentsAPI().EXPECT().UpdateOperation(mock.Anything, mock.Anything).
				Run(func(_ context.Context, request bundledeployments.UpdateOperationRequest) { recorded = request }).
				Return(&bundledeployments.Operation{SequenceId: 1}, recordErr)
			if testCase.saveActual {
				require.NoError(test, db.SaveState(ctx, unit.ResourceKey, "remote-id", &emptyIDState{Name: "actual successful write"}, nil, false))
			}
			cause := errors.New("original apply or wait failure")
			err = unit.recordFailure(db, &deployplan.PlanEntry{Import: true, ID: "remote-id", RemoteState: testCase.remote}, cause)
			if testCase.wantError == "" {
				assert.NoError(test, err)
			} else {
				assert.ErrorContains(test, err, testCase.wantError)
			}
			_, err = db.Finalize(ctx)
			if testCase.rejected {
				assert.ErrorContains(test, err, "operation rejected")
			} else {
				require.NoError(test, err)
			}
			require.NotNil(test, recorded.Operation)
			assert.Equal(test, bundledeployments.OperationStatusOperationStatusFailed, recorded.Operation.Status)
			assert.Equal(test, cause.Error(), recorded.Operation.ErrorMessage)
			assert.Equal(test, "remote-id", recorded.Operation.ResourceId)
			assert.JSONEq(test, testCase.wantState, recorded.Operation.State)
			assert.ElementsMatch(test, []string{"status", "error_message", "state", "resource_id"}, recorded.UpdateMask.Paths)
			raw, err := os.ReadFile(path)
			require.NoError(test, err)
			var persisted dstate.Database
			require.NoError(test, json.Unmarshal(raw, &persisted))
			_, fenced := persisted.Features[dstate.FeatureAdoptionProvenance]
			assert.Equal(test, testCase.wantFence, fenced)
		})
	}
}
