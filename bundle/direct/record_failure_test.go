package direct

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/bundle/direct/dstate"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/dms"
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
			wantState:    `{"state":{"name":"actual remote name"}}`,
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
