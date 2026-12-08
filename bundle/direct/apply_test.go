package direct

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/bundle/direct/dstate"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// emptyIDResource is a fake resource whose create and update return an empty id.
type emptyIDResource struct{}

type emptyIDState struct {
	Name string `json:"name"`
}

func (*emptyIDResource) New(client *databricks.WorkspaceClient) any {
	return &emptyIDResource{}
}

func (*emptyIDResource) PrepareState(input *emptyIDState) *emptyIDState {
	return input
}

func (*emptyIDResource) DoRead(ctx context.Context, id string) (*emptyIDState, error) {
	return &emptyIDState{}, nil
}

func (*emptyIDResource) DoCreate(ctx context.Context, newState *emptyIDState) (string, *emptyIDState, error) {
	return "", nil, nil
}

func (*emptyIDResource) DoUpdateWithID(ctx context.Context, id string, newState *emptyIDState, entry *dresources.PlanEntry) (string, *emptyIDState, error) {
	return "", nil, nil
}

func (*emptyIDResource) OverrideChangeDesc(ctx context.Context, path *structpath.PathNode, changedesc *dresources.ChangeDesc, remoteState any) error {
	return nil
}

func newEmptyIDDeploymentState(t *testing.T) *dstate.DeploymentState {
	t.Helper()
	db := &dstate.DeploymentState{}
	path := filepath.Join(t.TempDir(), "resources.json")
	require.NoError(t, db.Open(t.Context(), path, dstate.WritingFile, dstate.WithRecovery(true), dstate.OpenDmsArgs{}))
	return db
}

func finalizeEmptyIDState(t *testing.T, db *dstate.DeploymentState) {
	t.Helper()
	_, err := db.Finalize(t.Context())
	require.NoError(t, err)
}

func TestCreateFailsOnEmptyID(t *testing.T) {
	adapter, err := dresources.NewAdapter((*emptyIDResource)(nil), "fake", nil)
	require.NoError(t, err)
	db := newEmptyIDDeploymentState(t)
	defer finalizeEmptyIDState(t, db)
	d := &DeploymentUnit{ResourceKey: "resources.fakes.foo", Adapter: adapter}

	err = d.Create(t.Context(), db, &emptyIDState{Name: "foo"})
	require.EqualError(t, err, "create returned an empty resource id")

	_, ok := db.GetResourceEntry(d.ResourceKey)
	assert.False(t, ok)
}

// slowWaitResource is a fake resource whose WaitAfterCreate completes at once without a
// deadline and otherwise outlasts it, standing in for a wait longer than the max wait.
type slowWaitResource struct{}

func (*slowWaitResource) New(client *databricks.WorkspaceClient) any {
	return &slowWaitResource{}
}

func (*slowWaitResource) PrepareState(input *emptyIDState) *emptyIDState {
	return input
}

func (*slowWaitResource) DoRead(ctx context.Context, id string) (*emptyIDState, error) {
	return &emptyIDState{}, nil
}

func (*slowWaitResource) DoCreate(ctx context.Context, newState *emptyIDState) (string, *emptyIDState, error) {
	return "new-id", nil, nil
}

func (*slowWaitResource) DoUpdate(ctx context.Context, id string, newState *emptyIDState, entry *dresources.PlanEntry) (*emptyIDState, error) {
	return nil, nil
}

func (*slowWaitResource) WaitAfterCreate(ctx context.Context, id string, newState *emptyIDState) (*emptyIDState, error) {
	if _, ok := ctx.Deadline(); !ok {
		return nil, nil
	}
	_, err := waitForCtx(ctx)
	return nil, err
}

func TestCreateRecordsWhetherItWaited(t *testing.T) {
	tests := []struct {
		name          string
		maxWait       time.Duration
		wantNotWaited bool
	}{
		{
			name:    "no max wait",
			maxWait: maxWaitUnset,
		},
		{
			name:          "max wait skips the wait",
			maxWait:       0,
			wantNotWaited: true,
		},
		{
			name:          "max wait cuts the wait short",
			maxWait:       time.Millisecond,
			wantNotWaited: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			adapter, err := dresources.NewAdapter((*slowWaitResource)(nil), "fake", nil)
			require.NoError(t, err)
			db := newEmptyIDDeploymentState(t)
			defer finalizeEmptyIDState(t, db)
			d := &DeploymentUnit{ResourceKey: "resources.fakes.foo", Adapter: adapter, MaxWait: tc.maxWait}

			require.NoError(t, d.Create(t.Context(), db, &emptyIDState{Name: "foo"}))
			assert.Equal(t, tc.wantNotWaited, d.createNotWaited)
		})
	}
}

func TestUpdateWithIDFailsOnEmptyID(t *testing.T) {
	adapter, err := dresources.NewAdapter((*emptyIDResource)(nil), "fake", nil)
	require.NoError(t, err)
	db := newEmptyIDDeploymentState(t)
	defer finalizeEmptyIDState(t, db)
	d := &DeploymentUnit{ResourceKey: "resources.fakes.foo", Adapter: adapter}
	require.NoError(t, db.SaveState(t.Context(), d.ResourceKey, "old-id", &emptyIDState{Name: "foo"}, nil))

	err = d.UpdateWithID(t.Context(), db, "old-id", &emptyIDState{Name: "bar"}, &deployplan.PlanEntry{})
	require.EqualError(t, err, "update returned an empty resource id")

	assert.Equal(t, "old-id", db.GetResourceID(d.ResourceKey))
}

// goneAfterDeleteResource is a fake resource whose delete fails with a 400 and whose read reports
// the resource as gone. On UC secrets, a retry of an applied delete failed with a 400 "Path
// resolution failed" instead of a NotFound.
type goneAfterDeleteResource struct {
	deleteCalls int
}

// New returns the receiver so the test can read deleteCalls.
func (r *goneAfterDeleteResource) New(client *databricks.WorkspaceClient) any {
	return r
}

func (*goneAfterDeleteResource) PrepareState(input *emptyIDState) *emptyIDState {
	return input
}

func (*goneAfterDeleteResource) DoRead(ctx context.Context, id string) (*emptyIDState, error) {
	return nil, &apierr.APIError{StatusCode: http.StatusNotFound, ErrorCode: "NOT_FOUND", Message: "does not exist"}
}

func (*goneAfterDeleteResource) DoCreate(ctx context.Context, newState *emptyIDState) (string, *emptyIDState, error) {
	return "new-id", nil, nil
}

func (r *goneAfterDeleteResource) DoDelete(ctx context.Context, id string, _ *emptyIDState) error {
	r.deleteCalls++
	return &apierr.APIError{StatusCode: http.StatusBadRequest, ErrorCode: "INVALID_PARAMETER_VALUE", Message: "Path resolution failed"}
}

func (*goneAfterDeleteResource) OverrideChangeDesc(ctx context.Context, path *structpath.PathNode, changedesc *dresources.ChangeDesc, remoteState any) error {
	return nil
}

// A single DoDelete call that fails although the resource is gone: the SDK's own retry of an applied
// delete looks like this. Retries in libs/retry are covered by acceptance/bundle/resources/secrets/delete_transient_500.
func TestDeleteGoneDespiteErrorIsNotAWarning(t *testing.T) {
	var logs bytes.Buffer
	ctx := log.NewContext(t.Context(), slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: log.LevelDebug})))

	resource := &goneAfterDeleteResource{}
	adapter, err := dresources.NewAdapter(resource, "fake", nil)
	require.NoError(t, err)
	db := newEmptyIDDeploymentState(t)
	defer finalizeEmptyIDState(t, db)
	d := &DeploymentUnit{ResourceKey: "resources.fakes.foo", Adapter: adapter}
	require.NoError(t, db.SaveState(ctx, d.ResourceKey, "old-id", &emptyIDState{Name: "foo"}, nil))

	entry := &deployplan.PlanEntry{}
	require.NoError(t, d.Delete(ctx, db, "old-id", entry))
	assert.False(t, entry.Unbound)
	assert.True(t, entry.Deleted)
	assert.Equal(t, 1, resource.deleteCalls)
	assert.Contains(t, logs.String(), "level=DEBUG msg=\"Treating resources.fakes.foo id=old-id as already deleted despite delete error: Path resolution failed\"")
	assert.NotContains(t, logs.String(), "level=WARN msg=\"Treating")
}

type deleteOutcomeResource struct {
	emptyIDResource
	deleteErr error
	waitErr   error
	waitCalls int
}

func (resource *deleteOutcomeResource) New(client *databricks.WorkspaceClient) any {
	return resource
}

func (resource *deleteOutcomeResource) DoDelete(ctx context.Context, id string, state *emptyIDState) error {
	return resource.deleteErr
}

func (resource *deleteOutcomeResource) WaitAfterDelete(ctx context.Context, id string) error {
	resource.waitCalls++
	return resource.waitErr
}

func TestDeleteOutcomes(testingT *testing.T) {
	missing := &apierr.APIError{StatusCode: http.StatusNotFound, ErrorCode: "NOT_FOUND", Message: "does not exist"}
	denied := &apierr.APIError{StatusCode: http.StatusForbidden, ErrorCode: "PERMISSION_DENIED", Message: "not allowed"}
	for _, test := range []struct {
		name          string
		deleteErr     error
		waitErr       error
		wantErr       error
		wantStateID   string
		wantDeleted   bool
		wantUnbound   bool
		wantWaitCalls int
	}{
		{
			name:          "successful backend delete",
			wantDeleted:   true,
			wantWaitCalls: 1,
		},
		{
			name:      "first missing response clears state without waiting",
			deleteErr: missing,
			waitErr:   assert.AnError,
		},
		{
			name:        "permission denial unbinds without waiting",
			deleteErr:   denied,
			waitErr:     assert.AnError,
			wantUnbound: true,
		},
		{
			name:          "wait failure does not record a completed delete",
			waitErr:       assert.AnError,
			wantErr:       assert.AnError,
			wantWaitCalls: 1,
		},
		{
			name:        "unexpected error retains state",
			deleteErr:   assert.AnError,
			wantErr:     assert.AnError,
			wantStateID: "old-id",
		},
	} {
		testingT.Run(test.name, func(testingT *testing.T) {
			resource := &deleteOutcomeResource{deleteErr: test.deleteErr, waitErr: test.waitErr}
			adapter, err := dresources.NewAdapter(resource, "fake", nil)
			require.NoError(testingT, err)
			db := newEmptyIDDeploymentState(testingT)
			defer finalizeEmptyIDState(testingT, db)
			unit := &DeploymentUnit{ResourceKey: "resources.fakes.foo", Adapter: adapter, MaxWait: maxWaitUnset}
			require.NoError(testingT, db.SaveState(testingT.Context(), unit.ResourceKey, "old-id", &emptyIDState{Name: "foo"}, nil))
			entry := &deployplan.PlanEntry{}

			err = unit.Delete(testingT.Context(), db, "old-id", entry)

			if test.wantErr != nil {
				require.ErrorIs(testingT, err, test.wantErr)
			} else {
				require.NoError(testingT, err)
			}
			assert.Equal(testingT, test.wantDeleted, entry.Deleted)
			assert.Equal(testingT, test.wantUnbound, entry.Unbound)
			assert.Equal(testingT, test.wantWaitCalls, resource.waitCalls)
			assert.Equal(testingT, test.wantStateID, db.GetResourceID(unit.ResourceKey))
			if test.wantUnbound {
				assert.ErrorIs(testingT, entry.UnboundReason, test.deleteErr)
			} else {
				assert.NoError(testingT, entry.UnboundReason)
			}
		})
	}
}
