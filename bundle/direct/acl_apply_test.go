package direct

import (
	"context"
	"errors"
	"net/url"
	"testing"

	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/experimental/mocks"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/databricks/databricks-sdk-go/service/workspace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestUpdateOnlyACLWriteRetries(t *testing.T) {
	canceled := &apierr.APIError{StatusCode: 499, ErrorCode: "CANCELLED"}
	streamReset := errors.New("response body: stream error: stream ID 1; INTERNAL_ERROR; received from peer")
	// A cut-off body (io.ErrUnexpectedEOF) is retried for these idempotent writes, so use another error.
	transportFailure := &url.Error{Op: "Put", URL: "https://workspace.test", Err: errors.New("tls: handshake failure")}
	for _, resourceType := range []string{"jobs.permissions", "secret_scopes.permissions"} {
		for _, withID := range []bool{false, true} {
			for _, test := range []struct {
				name      string
				failures  []error
				wantError error
				cancel    bool
			}{
				{
					name:     "backend cancellation recovers",
					failures: []error{canceled},
				},
				{
					name:     "stream reset recovers",
					failures: []error{streamReset},
				},
				{
					name:      "cancellation retries are bounded and unwrapped",
					failures:  []error{canceled, canceled, canceled},
					wantError: canceled,
				},
				{
					name:      "permission denied is not retried",
					failures:  []error{apierr.ErrPermissionDenied},
					wantError: apierr.ErrPermissionDenied,
				},
				{
					name:      "unclassified transport errors are not retried",
					failures:  []error{transportFailure},
					wantError: transportFailure,
				},
				{
					name:      "caller cancellation stops retries",
					failures:  []error{canceled},
					wantError: context.Canceled,
					cancel:    true,
				},
			} {
				action := deployplan.Update
				label := string(action)
				if withID {
					label = "update_id"
				}
				t.Run(resourceType+"/"+label+"/"+test.name, func(t *testing.T) {
					ctx, cancel := context.WithCancel(env.Set(t.Context(), retry.IntervalMsVariable, "1"))
					defer cancel()
					client := mocks.NewMockWorkspaceClient(t)
					adapter, err := dresources.NewAdapter(dresources.SupportedResources[resourceType], resourceType, client.WorkspaceClient)
					require.NoError(t, err)
					var desired any
					var id string
					errorsToReturn := append([]error{}, test.failures...)
					if test.wantError == nil {
						errorsToReturn = append(errorsToReturn, nil)
					}
					switch resourceType {
					case "jobs.permissions":
						id = "/jobs/job"
						desired = &dresources.PermissionsState{
							ObjectID:      id,
							EmbeddedSlice: []dresources.StatePermission{{UserName: "alice", Level: iam.PermissionLevelCanView}},
						}
						request := iam.SetObjectPermissions{
							RequestObjectId:   "job",
							RequestObjectType: "jobs",
							AccessControlList: []iam.AccessControlRequest{{UserName: "alice", PermissionLevel: iam.PermissionLevelCanView}},
						}
						for _, writeError := range errorsToReturn {
							client.GetMockPermissionsAPI().EXPECT().Set(mock.Anything, request).
								Run(func(context.Context, iam.SetObjectPermissions) {
									if test.cancel {
										cancel()
									}
								}).Return(nil, writeError).Once()
						}
					case "secret_scopes.permissions":
						id = "scope"
						desired = &dresources.SecretScopeAclsState{
							ScopeName: id,
							Acls:      []workspace.AclItem{{Principal: "alice", Permission: workspace.AclPermissionRead}},
						}
						for _, writeError := range errorsToReturn {
							client.GetMockSecretsAPI().EXPECT().ListAclsAll(mock.Anything, workspace.ListAclsRequest{Scope: id}).Return(nil, nil).Once()
							client.GetMockSecretsAPI().EXPECT().PutAcl(mock.Anything, workspace.PutAcl{Scope: id, Principal: "alice", Permission: workspace.AclPermissionRead}).
								Run(func(context.Context, workspace.PutAcl) {
									if test.cancel {
										cancel()
									}
								}).Return(writeError).Once()
						}
					}
					db := newEmptyIDDeploymentState(t)
					defer finalizeEmptyIDState(t, db)
					unit := &DeploymentUnit{ResourceKey: "resources." + resourceType, Adapter: adapter}
					entry := &deployplan.PlanEntry{Action: action, ChangesID: withID}
					if withID {
						err = unit.UpdateWithID(ctx, db, "old-id", desired, entry)
					} else {
						err = unit.Update(ctx, db, id, desired, entry)
					}
					if test.wantError != nil {
						require.ErrorIs(t, err, test.wantError)
						_, wrapped := errors.AsType[*dresources.RetrySafeError](err)
						assert.False(t, wrapped)
						assert.Empty(t, db.GetResourceID(unit.ResourceKey))
					} else {
						require.NoError(t, err)
						assert.Equal(t, id, db.GetResourceID(unit.ResourceKey))
					}
				})
			}
		}
	}
}

func TestUnmarkedUpdateDoesNotRetryUncertainErrors(t *testing.T) {
	assert.False(t, isRetryableUpdate(t.Context(), &apierr.APIError{StatusCode: 499, ErrorCode: "CANCELLED"}))
	assert.False(t, isRetryableUpdate(t.Context(), errors.New("response body: stream error: stream ID 1; INTERNAL_ERROR; received from peer")))
}
