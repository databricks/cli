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
	require.NoError(t, db.SaveState(t.Context(), d.ResourceKey, "old-id", &emptyIDState{Name: "foo"}, nil, false))

	err = d.UpdateWithID(t.Context(), db, "old-id", &emptyIDState{Name: "bar"}, &deployplan.PlanEntry{})
	require.EqualError(t, err, "update returned an empty resource id")

	assert.Equal(t, "old-id", db.GetResourceID(d.ResourceKey))
}

type lateIDResource struct {
	updated     bool
	readCalls   int
	readError   error
	updateError error
}

func (resource *lateIDResource) New(_ *databricks.WorkspaceClient) any {
	return resource
}

func (*lateIDResource) PrepareState(input *emptyIDState) *emptyIDState {
	return input
}

func (*lateIDResource) IDFromState(state *emptyIDState) string {
	return state.Name
}

func (resource *lateIDResource) DoRead(_ context.Context, _ string) (*emptyIDState, error) {
	resource.readCalls++
	if resource.readError != nil {
		return nil, resource.readError
	}
	if resource.updated {
		return &emptyIDState{Name: "after"}, nil
	}
	return &emptyIDState{Name: "before"}, nil
}

func (resource *lateIDResource) DoUpdate(_ context.Context, _ string, _ *emptyIDState, _ *dresources.PlanEntry) (*emptyIDState, error) {
	if resource.updateError != nil {
		return nil, resource.updateError
	}
	resource.updated = true
	return nil, nil
}

func TestDeployLateIDRefreshesPostUpdateReferences(t *testing.T) {
	for name, mode := range map[string]dstate.Mode{"file": dstate.WritingFile, "history": dstate.WritingDeploymentHistoryShadow} {
		t.Run(name, func(t *testing.T) {
			resource := &lateIDResource{}
			adapter, err := dresources.NewAdapter(resource, "fake", nil)
			require.NoError(t, err)
			db := &dstate.DeploymentState{}
			require.NoError(t, db.Open(t.Context(), filepath.Join(t.TempDir(), "resources.json"), mode, dstate.WithRecovery(true), dstate.OpenDmsArgs{}))
			defer finalizeEmptyIDState(t, db)
			unit := &DeploymentUnit{ResourceKey: "resources.fakes.foo", Adapter: adapter}
			entry := &deployplan.PlanEntry{Action: deployplan.Update}

			require.NoError(t, unit.Deploy(t.Context(), db, &emptyIDState{Name: "resolved-id"}, entry.Action, entry))
			assert.Equal(t, "resolved-id", entry.ID)
			if db.RecordsHistory() {
				assert.Equal(t, &emptyIDState{Name: "before"}, entry.RemoteState)
				assert.Equal(t, 1, resource.readCalls)
			} else {
				assert.Nil(t, entry.RemoteState)
				assert.Zero(t, resource.readCalls)
			}
			require.NoError(t, unit.refreshRemoteState(t.Context(), entry.ID))
			plan := deployplan.NewPlanDirect()
			plan.Plan[unit.ResourceKey] = entry
			deployment := &DeploymentBundle{Plan: plan}
			deployment.RemoteStateCache.Store(unit.ResourceKey, unit.RemoteState)
			path, err := structpath.ParsePath(unit.ResourceKey + ".name")
			require.NoError(t, err)
			value, err := deployment.LookupReferencePostDeploy(t.Context(), path)
			require.NoError(t, err)
			assert.Equal(t, "after", value)
		})
	}
}

func TestDeployLateIDReadFailure(t *testing.T) {
	for name, mode := range map[string]dstate.Mode{"file": dstate.WritingFile, "history": dstate.WritingDeploymentHistoryShadow} {
		t.Run(name, func(t *testing.T) {
			resource := &lateIDResource{readError: apierr.ErrPermissionDenied}
			adapter, err := dresources.NewAdapter(resource, "fake", nil)
			require.NoError(t, err)
			db := &dstate.DeploymentState{}
			require.NoError(t, db.Open(t.Context(), filepath.Join(t.TempDir(), "resources.json"), mode, dstate.WithRecovery(true), dstate.OpenDmsArgs{}))
			defer finalizeEmptyIDState(t, db)
			unit := &DeploymentUnit{ResourceKey: "resources.fakes.foo", Adapter: adapter}
			entry := &deployplan.PlanEntry{Action: deployplan.Update}

			err = unit.Deploy(t.Context(), db, &emptyIDState{Name: "resolved-id"}, entry.Action, entry)
			if db.RecordsHistory() {
				require.ErrorIs(t, err, apierr.ErrPermissionDenied)
				assert.False(t, resource.updated)
				assert.Empty(t, db.GetResourceID(unit.ResourceKey))
			} else {
				require.NoError(t, err)
				assert.True(t, resource.updated)
				assert.Equal(t, "resolved-id", db.GetResourceID(unit.ResourceKey))
			}
			assert.Nil(t, entry.RemoteState)
		})
	}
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
	require.NoError(t, db.SaveState(ctx, d.ResourceKey, "old-id", &emptyIDState{Name: "foo"}, nil, false))

	require.NoError(t, d.Delete(ctx, db, "old-id"))
	assert.Equal(t, 1, resource.deleteCalls)
	assert.Contains(t, logs.String(), "level=DEBUG msg=\"Treating resources.fakes.foo id=old-id as already deleted despite delete error: Path resolution failed\"")
	assert.NotContains(t, logs.String(), "level=WARN msg=\"Treating")
}
