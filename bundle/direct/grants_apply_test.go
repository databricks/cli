package direct

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/bundle/direct/dstate"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/experimental/mocks"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestDeployGrantsSnapshotRetryBoundary(t *testing.T) {
	transient := &apierr.APIError{StatusCode: 504, ErrorCode: "TEMPORARILY_UNAVAILABLE"}
	unexplainedEOF := &url.Error{Op: "Get", URL: "https://workspace.test", Err: io.ErrUnexpectedEOF}
	for _, test := range []struct {
		name          string
		readErrors    []error
		wantError     error
		withID        bool
		managed       bool
		pending       bool
		history       bool
		plannedRemote bool
		writeErrors   []error
	}{
		{
			name: "additive first update needs no snapshot without history",
		},
		{
			name:    "additive first update reads actual assignments for history",
			history: true,
		},
		{
			name:       "persistent read failure is not multiplied by update retries",
			readErrors: []error{transient, transient, transient},
			wantError:  transient,
			history:    true,
		},
		{
			name:       "transient read recovers before writing",
			readErrors: []error{transient},
			history:    true,
		},
		{
			name:       "read-only transport failure also recovers",
			readErrors: []error{unexplainedEOF},
			history:    true,
		},
		{
			name:       "forbidden read never writes",
			readErrors: []error{apierr.ErrPermissionDenied},
			wantError:  apierr.ErrPermissionDenied,
			history:    true,
		},
		{
			name:       "not found does not retry or fabricate a snapshot",
			readErrors: []error{apierr.ErrResourceDoesNotExist},
			wantError:  apierr.ErrResourceDoesNotExist,
			history:    true,
		},
		{
			name:   "renamed parent reads the resolved identity",
			withID: true,
		},
		{
			name:    "managed resource with no planning snapshot reads before writing",
			managed: true,
		},
		{
			name:    "pending adoption follows a recreated parent's resolved identity",
			pending: true,
			history: true,
		},
		{
			name:          "planned snapshot avoids a second read",
			plannedRemote: true,
		},
		{
			name:        "update retries do not refetch the snapshot",
			history:     true,
			writeErrors: []error{transient},
		},
		{
			name:        "additive update retries backend cancellation without reading",
			writeErrors: []error{&apierr.APIError{StatusCode: 499, ErrorCode: "CANCELLED"}},
		},
		{
			name:        "additive update retries stream resets without reading",
			writeErrors: []error{errors.New("response body: stream error: stream ID 1; INTERNAL_ERROR; received from peer")},
		},
		{
			name:        "renamed update retries backend cancellation without refetching",
			withID:      true,
			writeErrors: []error{&apierr.APIError{StatusCode: 499, ErrorCode: "UNKNOWN"}},
		},
		{
			name:          "planned update retries stream resets without refetching",
			plannedRemote: true,
			writeErrors:   []error{errors.New("response body: stream error: stream ID 1; INTERNAL_ERROR; received from peer")},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
			client := mocks.NewMockWorkspaceClient(t)
			adapter, err := dresources.NewAdapter((*dresources.ResourceGrants)(nil), "schemas.grants", client.WorkspaceClient)
			require.NoError(t, err)
			unit := &DeploymentUnit{ResourceKey: "resources.schemas.foo.grants", Adapter: adapter}
			var db *dstate.DeploymentState
			if test.pending || test.history {
				data := dstate.NewDatabase("lineage", 1)
				if test.history {
					data.Features = map[string]struct{}{dstate.FeatureDeploymentHistoryShadow: {}}
				}
				if test.pending {
					data.State[unit.ResourceKey] = dstate.ResourceEntry{
						ID:              "schema/main.old",
						State:           json.RawMessage(`{"securable_type":"schema","full_name":"main.old"}`),
						AdoptionPending: true,
					}
				}
				db = &dstate.DeploymentState{}
				db.OpenWithData(filepath.Join(t.TempDir(), "resources.json"), data)
				require.NoError(t, db.UpgradeToWrite())
			} else {
				db = newEmptyIDDeploymentState(t)
			}
			defer finalizeEmptyIDState(t, db)
			remote := &dresources.GrantsState{
				SecurableType: "schema",
				FullName:      "main.resolved",
				EmbeddedSlice: []catalog.PrivilegeAssignment{
					{Principal: "alice", Privileges: []catalog.Privilege{catalog.PrivilegeManage}},
					{Principal: "bob", Privileges: []catalog.Privilege{catalog.PrivilegeManage}},
				},
			}
			desired := &dresources.GrantsState{
				SecurableType: "schema",
				FullName:      "main.resolved",
				EmbeddedSlice: []catalog.PrivilegeAssignment{{Principal: "alice", Privileges: []catalog.Privilege{catalog.PrivilegeUseSchema}}},
			}
			entry := &deployplan.PlanEntry{Action: deployplan.Update, AddOnly: !test.managed && !test.withID && !test.plannedRemote}
			if test.withID {
				require.NoError(t, db.SaveState(ctx, unit.ResourceKey, "schema/main.old", desired, nil, false))
			} else if test.managed {
				require.NoError(t, db.SaveState(ctx, unit.ResourceKey, "schema/main.resolved", desired, nil, false))
			}
			if test.withID {
				entry.Action = deployplan.UpdateWithID
			}
			if test.plannedRemote {
				entry.RemoteState = remote
			} else if test.history || !entry.AddOnly {
				request := catalog.GetGrantRequest{SecurableType: "schema", FullName: "main.resolved"}
				readContext := mock.MatchedBy(func(ctx context.Context) bool { return retry.RetriedByCaller(ctx) })
				for _, readError := range test.readErrors {
					client.GetMockGrantsAPI().EXPECT().Get(readContext, request).Return(nil, readError).Once()
				}
				if test.wantError == nil {
					client.GetMockGrantsAPI().EXPECT().Get(readContext, request).
						Return(&catalog.GetPermissionsResponse{PrivilegeAssignments: remote.EmbeddedSlice}, nil).Once()
				}
			}
			if test.wantError == nil {
				changes := []catalog.PermissionsChange{
					{Principal: "alice", Add: []catalog.Privilege{catalog.PrivilegeUseSchema}},
				}
				if !entry.AddOnly {
					changes[0].Remove = []catalog.Privilege{catalog.PrivilegeAllPrivileges, catalog.PrivilegeManage}
					changes = append(changes, catalog.PermissionsChange{Principal: "bob", Remove: []catalog.Privilege{catalog.PrivilegeAllPrivileges, catalog.PrivilegeManage}})
				}
				request := catalog.UpdatePermissions{
					SecurableType: "schema",
					FullName:      "main.resolved",
					Changes:       changes,
				}
				for _, writeError := range test.writeErrors {
					client.GetMockGrantsAPI().EXPECT().Update(mock.Anything, request).Return(nil, writeError).Once()
				}
				client.GetMockGrantsAPI().EXPECT().Update(mock.Anything, request).Return(&catalog.UpdatePermissionsResponse{}, nil).Once()
			}
			err = unit.Deploy(ctx, db, desired, entry.Action, entry)
			if test.wantError != nil {
				require.ErrorIs(t, err, test.wantError)
				assert.ErrorContains(t, err, `reading id="schema/main.resolved" before updating`)
				assert.Nil(t, entry.RemoteState)
				assert.Empty(t, db.GetResourceID(unit.ResourceKey))
			} else {
				require.NoError(t, err)
				if test.plannedRemote || test.history || !entry.AddOnly {
					require.NotNil(t, entry.RemoteState)
					assert.Equal(t, remote.EmbeddedSlice, entry.RemoteState.(*dresources.GrantsState).EmbeddedSlice)
				} else {
					assert.Nil(t, entry.RemoteState)
				}
				assert.Equal(t, "schema/main.resolved", db.GetResourceID(unit.ResourceKey))
				assert.Nil(t, unit.RemoteState)
				statePath := db.Path
				finalizeEmptyIDState(t, db)
				raw, err := os.ReadFile(statePath)
				require.NoError(t, err)
				var persisted dstate.Database
				require.NoError(t, json.Unmarshal(raw, &persisted))
				assert.Equal(t, entry.AddOnly, persisted.State[unit.ResourceKey].AdoptionPending)
			}
		})
	}
}
