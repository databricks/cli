package direct

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/bundle/direct/dstate"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/common"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/databricks/databricks-sdk-go/service/jobs"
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

// progressIDResource is a fake resource whose create reports progress for one id and returns another.
type progressIDResource struct{}

func (*progressIDResource) New(client *databricks.WorkspaceClient) any {
	return &progressIDResource{}
}

func (*progressIDResource) PrepareState(input *emptyIDState) *emptyIDState {
	return input
}

func (*progressIDResource) DoRead(ctx context.Context, id string) (*emptyIDState, error) {
	return &emptyIDState{}, nil
}

func (*progressIDResource) DoCreate(ctx context.Context, newState *emptyIDState) (string, *emptyIDState, error) {
	dresources.Progress(ctx, "reported-id", newState, "finishing it")
	return "other-id", nil, nil
}

func (*progressIDResource) DoUpdate(ctx context.Context, id string, newState *emptyIDState, entry *dresources.PlanEntry) (*emptyIDState, error) {
	return nil, nil
}

func TestCreateFailsOnIDOtherThanProgressID(t *testing.T) {
	adapter, err := dresources.NewAdapter((*progressIDResource)(nil), "fake", nil)
	require.NoError(t, err)
	db := newEmptyIDDeploymentState(t)
	defer finalizeEmptyIDState(t, db)
	d := &DeploymentUnit{ResourceKey: "resources.fakes.foo", Adapter: adapter}

	err = d.Create(t.Context(), db, &emptyIDState{Name: "foo"})
	require.EqualError(t, err, "internal error: create returned id=other-id, but reported progress for id=reported-id")

	// The progress report stays recorded, so the resource it names is still tracked.
	assert.Equal(t, "reported-id", db.GetResourceID(d.ResourceKey))
}

// emptyProgressIDResource is a fake resource whose create reports progress without an id.
type emptyProgressIDResource struct{ progressIDResource }

func (*emptyProgressIDResource) New(client *databricks.WorkspaceClient) any {
	return &emptyProgressIDResource{}
}

func (*emptyProgressIDResource) DoCreate(ctx context.Context, newState *emptyIDState) (string, *emptyIDState, error) {
	dresources.Progress(ctx, "", newState, "finishing it")
	return "new-id", nil, nil
}

func TestCreateFailsOnProgressWithoutID(t *testing.T) {
	adapter, err := dresources.NewAdapter((*emptyProgressIDResource)(nil), "fake", nil)
	require.NoError(t, err)
	db := newEmptyIDDeploymentState(t)
	defer finalizeEmptyIDState(t, db)
	d := &DeploymentUnit{ResourceKey: "resources.fakes.foo", Adapter: adapter}

	err = d.Create(t.Context(), db, &emptyIDState{Name: "foo"})
	require.EqualError(t, err, `internal error: progress of "finishing it" reported without an id`)
	// The create itself succeeded, so the resource is still recorded before the deploy fails.
	assert.Equal(t, "new-id", db.GetResourceID(d.ResourceKey))
}

// slowWaitResource is a fake resource whose DoCreate waits under WaitCapped: the wait completes at
// once without a deadline and otherwise outlasts it, standing in for a wait longer than the max
// wait. It reports progress first, so a wait the max wait stopped leaves the state it recorded.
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
	dresources.Progress(ctx, "new-id", &emptyIDState{Name: "partial"}, "waiting for it")
	_, _, err := dresources.WaitCapped(ctx, "creation of fake", func(ctx context.Context) (struct{}, error) {
		if _, ok := ctx.Deadline(); !ok {
			return struct{}{}, nil
		}
		return waitForCtx(ctx)
	})
	return "new-id", nil, err
}

func (*slowWaitResource) DoUpdate(ctx context.Context, id string, newState *emptyIDState, entry *dresources.PlanEntry) (*emptyIDState, error) {
	return nil, nil
}

func TestCreateRecordsWhetherItWaited(t *testing.T) {
	tests := []struct {
		name          string
		maxWait       time.Duration
		wantNotWaited bool
		wantState     string
	}{
		{
			name:      "no max wait",
			maxWait:   maxWaitUnset,
			wantState: `{"name":"foo"}`,
		},
		{
			name:          "max wait skips the wait",
			maxWait:       0,
			wantNotWaited: true,
			wantState:     `{"name":"partial"}`,
		},
		{
			name:          "max wait cuts the wait short",
			maxWait:       time.Millisecond,
			wantNotWaited: true,
			wantState:     `{"name":"partial"}`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			adapter, err := dresources.NewAdapter((*slowWaitResource)(nil), "fake", nil)
			require.NoError(t, err)
			path := filepath.Join(t.TempDir(), "resources.json")
			db := &dstate.DeploymentState{}
			require.NoError(t, db.Open(t.Context(), path, dstate.WritingFile, dstate.WithRecovery(true), dstate.OpenDmsArgs{}))
			d := &DeploymentUnit{ResourceKey: "resources.fakes.foo", Adapter: adapter, MaxWait: tc.maxWait}

			require.NoError(t, d.Create(t.Context(), db, &emptyIDState{Name: "foo"}))
			assert.Equal(t, tc.wantNotWaited, d.createNotWaited)
			finalizeEmptyIDState(t, db)

			saved := &dstate.DeploymentState{}
			require.NoError(t, saved.Open(t.Context(), path, dstate.ReadingFile, dstate.WithRecovery(false), dstate.OpenDmsArgs{}))
			entry, ok := saved.GetResourceEntry(d.ResourceKey)
			require.True(t, ok)
			assert.JSONEq(t, tc.wantState, string(entry.State))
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

// goneAfterDeleteResource models a delete error followed by a read that can confirm the resource
// is gone, without establishing who deleted it. On UC secrets, a retry of an applied delete
// failed with a 400 "Path resolution failed" instead of a NotFound.
type goneAfterDeleteResource struct {
	deleteCalls  int
	deleteErrors []error
	readState    *emptyIDState
	readError    error
	createError  error
	gone         bool
	waitCalls    int
	waitError    error
}

// New returns the receiver so the test can read deleteCalls.
func (r *goneAfterDeleteResource) New(client *databricks.WorkspaceClient) any {
	return r
}

func (*goneAfterDeleteResource) PrepareState(input *emptyIDState) *emptyIDState {
	return input
}

func (r *goneAfterDeleteResource) DoRead(ctx context.Context, id string) (*emptyIDState, error) {
	return r.readState, r.readError
}

func (r *goneAfterDeleteResource) DoCreate(ctx context.Context, newState *emptyIDState) (string, *emptyIDState, error) {
	if r.createError != nil {
		return "", nil, r.createError
	}
	return "new-id", nil, nil
}

func (r *goneAfterDeleteResource) DoDelete(ctx context.Context, id string, _ *emptyIDState) error {
	err := r.deleteErrors[r.deleteCalls]
	r.deleteCalls++
	return err
}

func (r *goneAfterDeleteResource) Status(_ context.Context, _ *emptyIDState) (dresources.ResourceStatus, error) {
	if r.gone {
		return dresources.StatusDeleting, nil
	}
	return dresources.StatusReady, nil
}

func (r *goneAfterDeleteResource) WaitAfterDelete(ctx context.Context, id string) error {
	r.waitCalls++
	return r.waitError
}

func (*goneAfterDeleteResource) OverrideChangeDesc(ctx context.Context, path *structpath.PathNode, changedesc *dresources.ChangeDesc, remoteState any) error {
	return nil
}

// A single DoDelete call can fail although the resource is gone; that alone says nothing about
// whether this call or another actor deleted it. Engine-visible retries are covered by
// acceptance/bundle/resources/secrets/delete_transient_500.
func TestDeleteGoneDespiteErrorIsNotAWarning(t *testing.T) {
	var logs bytes.Buffer
	ctx := log.NewContext(t.Context(), slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: log.LevelDebug})))

	resource := &goneAfterDeleteResource{
		deleteErrors: []error{&apierr.APIError{StatusCode: http.StatusBadRequest, ErrorCode: "INVALID_PARAMETER_VALUE", Message: "Path resolution failed"}},
		readError:    apierr.ErrResourceDoesNotExist,
	}
	adapter, err := dresources.NewAdapter(resource, "fake", nil)
	require.NoError(t, err)
	db := newEmptyIDDeploymentState(t)
	defer finalizeEmptyIDState(t, db)
	d := &DeploymentUnit{ResourceKey: "resources.fakes.foo", Adapter: adapter, MaxWait: maxWaitUnset}
	require.NoError(t, db.SaveState(ctx, d.ResourceKey, "old-id", &emptyIDState{Name: "foo"}, nil))

	entry := &deployplan.PlanEntry{}
	require.NoError(t, d.Delete(ctx, db, "old-id", entry))
	assert.False(t, entry.Unbound)
	assert.False(t, entry.Deleted)
	assert.Equal(t, 1, resource.deleteCalls)
	assert.Equal(t, 1, resource.waitCalls)
	assert.Contains(t, logs.String(), "level=DEBUG msg=\"Treating resources.fakes.foo id=old-id as already deleted despite delete error: Path resolution failed\"")
	assert.NotContains(t, logs.String(), "level=WARN msg=\"Treating")
}

// seedDeploymentState writes a state file at path that holds key saved at id, as an earlier deploy
// left it.
func seedDeploymentState(t *testing.T, path, key, id string, state any, dependsOn []deployplan.DependsOnEntry) {
	t.Helper()
	db := &dstate.DeploymentState{}
	require.NoError(t, db.Open(t.Context(), path, dstate.WritingFile, dstate.WithRecovery(true), dstate.OpenDmsArgs{}))
	require.NoError(t, db.SaveState(t.Context(), key, id, state, dependsOn))
	_, err := db.Finalize(t.Context())
	require.NoError(t, err)
}

// finalizedStateEntry finalizes db, which was opened on path, and returns what it wrote for key.
func finalizedStateEntry(t *testing.T, db *dstate.DeploymentState, path, key string) dstate.ResourceEntry {
	t.Helper()
	_, err := db.Finalize(t.Context())
	require.NoError(t, err)
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	var database dstate.Database
	require.NoError(t, json.Unmarshal(data, &database))
	return database.State[key]
}

// schemaState is the state of the schema main.src with the given backend-assigned fields.
func schemaState(storageRoot, schemaID string) *dresources.SchemaState {
	state := &dresources.SchemaState{SchemaId: schemaID}
	state.CatalogName = "main"
	state.Name = "src"
	state.StorageRoot = storageRoot
	return state
}

// A state-only update for a changed depends_on keeps the saved state, which can hold fields the config
// does not (storage_root here, which the backend assigns), and changes only the edges. A saved state
// that lacks the internal ID takes the config-derived state, as it always did, and records the ID.
func TestRecordStateStateOnlyUpdate(t *testing.T) {
	adapter, err := dresources.NewAdapter((*dresources.ResourceSchema)(nil), "schemas", nil)
	require.NoError(t, err)

	const key = "resources.schemas.src"
	const id = "main.src"
	edges := []deployplan.DependsOnEntry{{Node: "resources.jobs.job1", Label: "depends_on"}}
	remote := &catalog.SchemaInfo{CatalogName: "main", Name: "src", SchemaId: "schema-id-1", StorageRoot: "s3://root/src"}
	configState := schemaState("", "")

	t.Run("depends_on only keeps the saved state", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "resources.json")
		saved := schemaState("s3://root/src", "schema-id-1")
		seedDeploymentState(t, path, key, id, saved, nil)

		db := &dstate.DeploymentState{}
		require.NoError(t, db.Open(t.Context(), path, dstate.WritingFile, dstate.WithRecovery(true), dstate.OpenDmsArgs{}))
		d := &DeploymentUnit{ResourceKey: key, Adapter: adapter, DependsOn: edges}
		require.NoError(t, d.RecordState(t.Context(), db, id, configState, &deployplan.PlanEntry{RemoteState: remote}))

		entry := finalizedStateEntry(t, db, path, key)
		assert.Equal(t, edges, entry.DependsOn)
		var got dresources.SchemaState
		require.NoError(t, json.Unmarshal(entry.State, &got))
		assert.Equal(t, "s3://root/src", got.StorageRoot)
		assert.Equal(t, "schema-id-1", got.SchemaId)
	})

	t.Run("depends_on only keeps the saved id after replacement", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "resources.json")
		saved := schemaState("s3://root/src", "schema-id-1")
		seedDeploymentState(t, path, key, id, saved, nil)

		db := &dstate.DeploymentState{}
		require.NoError(t, db.Open(t.Context(), path, dstate.WritingFile, dstate.WithRecovery(true), dstate.OpenDmsArgs{}))
		d := &DeploymentUnit{ResourceKey: key, Adapter: adapter, DependsOn: edges}
		replaced := &catalog.SchemaInfo{CatalogName: "main", Name: "src", SchemaId: "schema-id-2"}
		require.NoError(t, d.RecordState(t.Context(), db, id, configState, &deployplan.PlanEntry{RemoteState: replaced}))

		entry := finalizedStateEntry(t, db, path, key)
		assert.Equal(t, edges, entry.DependsOn)
		var got dresources.SchemaState
		require.NoError(t, json.Unmarshal(entry.State, &got))
		assert.Equal(t, "s3://root/src", got.StorageRoot)
		assert.Equal(t, "schema-id-1", got.SchemaId)
	})

	t.Run("missing internal id saves the config-derived state with the id", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "resources.json")
		saved := schemaState("s3://root/src", "")
		seedDeploymentState(t, path, key, id, saved, nil)

		db := &dstate.DeploymentState{}
		require.NoError(t, db.Open(t.Context(), path, dstate.WritingFile, dstate.WithRecovery(true), dstate.OpenDmsArgs{}))
		d := &DeploymentUnit{ResourceKey: key, Adapter: adapter, DependsOn: edges}
		require.NoError(t, d.RecordState(t.Context(), db, id, configState, &deployplan.PlanEntry{RemoteState: remote}))

		entry := finalizedStateEntry(t, db, path, key)
		assert.Equal(t, edges, entry.DependsOn)
		var got dresources.SchemaState
		require.NoError(t, json.Unmarshal(entry.State, &got))
		assert.Equal(t, "schema-id-1", got.SchemaId)
		assert.Empty(t, got.StorageRoot)
	})
}

func TestDeletePermissionWarningFollowsStateRemoval(testingT *testing.T) {
	denied := &apierr.APIError{StatusCode: http.StatusForbidden, ErrorCode: "PERMISSION_DENIED", Message: "not allowed"}
	resource := &goneAfterDeleteResource{
		deleteErrors: []error{denied},
		waitError:    assert.AnError,
	}
	adapter, err := dresources.NewAdapter(resource, "fake", nil)
	require.NoError(testingT, err)
	db := newEmptyIDDeploymentState(testingT)
	defer finalizeEmptyIDState(testingT, db)
	unit := &DeploymentUnit{ResourceKey: "resources.fakes.foo", Adapter: adapter, MaxWait: maxWaitUnset}
	require.NoError(testingT, db.SaveState(testingT.Context(), unit.ResourceKey, "old-id", &emptyIDState{Name: "foo"}, nil))
	entry := &deployplan.PlanEntry{}
	var logs bytes.Buffer
	warningCount := 0
	wantMessage := "Removed fakes.foo from state (id=old-id); delete permission denied, remote deletion not confirmed: not allowed"
	ctx := log.NewContext(testingT.Context(), slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{
		Level: slog.LevelWarn,
		ReplaceAttr: func(_ []string, attribute slog.Attr) slog.Attr {
			if attribute.Key == slog.MessageKey {
				warningCount++
				assert.Equal(testingT, wantMessage, attribute.Value.String())
				assert.Empty(testingT, db.GetResourceID(unit.ResourceKey))
				assert.True(testingT, entry.Unbound)
				assert.False(testingT, entry.UnboundByParent)
			}
			return attribute
		},
	})))

	require.NoError(testingT, unit.Delete(ctx, db, "old-id", entry))
	assert.Equal(testingT, 1, warningCount)
	assert.Equal(testingT, 1, resource.deleteCalls)
	assert.Zero(testingT, resource.waitCalls)
	assert.False(testingT, entry.Deleted)
}

func TestDeleteOutcomes(testingT *testing.T) {
	missing := &apierr.APIError{StatusCode: http.StatusNotFound, ErrorCode: "NOT_FOUND", Message: "does not exist"}
	denied := &apierr.APIError{StatusCode: http.StatusForbidden, ErrorCode: "PERMISSION_DENIED", Message: "not allowed"}
	managed := apierr.GetAPIError(testingT.Context(), common.ResponseWrapper{
		Response:   &http.Response{StatusCode: http.StatusBadRequest, Request: httptest.NewRequest(http.MethodDelete, "/resource", nil)},
		ReadCloser: io.NopCloser(bytes.NewBufferString(`{"error_code":"BAD_REQUEST","message":"managed by parent","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","metadata":{"declarative_context":"MANAGED_BY_PARENT"}}]}`)),
	})
	require.True(testingT, isManagedByParent(managed))
	badRequest := &apierr.APIError{StatusCode: http.StatusBadRequest, ErrorCode: "INVALID_PARAMETER_VALUE", Message: "Path resolution failed"}
	transient := &apierr.APIError{StatusCode: http.StatusGatewayTimeout, ErrorCode: "INJECTED", Message: "transient delete failure"}
	for _, test := range []struct {
		name                string
		deleteErrors        []error
		readState           *emptyIDState
		readError           error
		gone                bool
		waitErr             error
		wantErr             error
		wantStateID         string
		wantPending         bool
		wantDeleted         bool
		wantUnbound         bool
		wantUnboundByParent bool
		wantWaitCalls       int
	}{
		{
			name:          "successful backend delete",
			deleteErrors:  []error{nil},
			wantDeleted:   true,
			wantWaitCalls: 1,
		},
		{
			name:         "first missing response clears state without waiting",
			deleteErrors: []error{missing},
			waitErr:      assert.AnError,
		},
		{
			name:         "permission denial unbinds without waiting",
			deleteErrors: []error{denied},
			waitErr:      assert.AnError,
			wantUnbound:  true,
		},
		{
			name:                "managed parent rejection unbinds without waiting",
			deleteErrors:        []error{managed},
			waitErr:             assert.AnError,
			wantUnbound:         true,
			wantUnboundByParent: true,
		},
		{
			name:          "first error and missing read wait without attributing deletion",
			deleteErrors:  []error{badRequest},
			readError:     missing,
			wantWaitCalls: 1,
		},
		{
			name:          "first error and terminal teardown wait without attributing deletion",
			deleteErrors:  []error{badRequest},
			readState:     &emptyIDState{Name: "foo"},
			gone:          true,
			wantWaitCalls: 1,
		},
		{
			name:          "missing after an engine retry counts deletion",
			deleteErrors:  []error{transient, missing},
			wantDeleted:   true,
			wantWaitCalls: 1,
		},
		{
			name:          "exhausted engine retries and missing read count deletion",
			deleteErrors:  []error{transient, transient, transient},
			readError:     missing,
			wantDeleted:   true,
			wantWaitCalls: 1,
		},
		{
			name:          "wait failure does not record a completed delete and keeps the entry marked",
			deleteErrors:  []error{nil},
			waitErr:       assert.AnError,
			wantErr:       assert.AnError,
			wantWaitCalls: 1,
			wantStateID:   "old-id",
			wantPending:   true,
		},
		{
			name:          "uncounted recovery wait failure remains a failure",
			deleteErrors:  []error{badRequest},
			readError:     missing,
			waitErr:       assert.AnError,
			wantErr:       assert.AnError,
			wantWaitCalls: 1,
			wantStateID:   "old-id",
			wantPending:   true,
		},
		{
			name:         "unexpected error retains state",
			deleteErrors: []error{assert.AnError},
			wantErr:      assert.AnError,
			wantStateID:  "old-id",
		},
		{
			name:         "present resource preserves error and state",
			deleteErrors: []error{badRequest},
			readState:    &emptyIDState{Name: "foo"},
			wantErr:      badRequest,
			wantStateID:  "old-id",
		},
		{
			name:         "inconclusive read preserves error and state",
			deleteErrors: []error{badRequest},
			readError:    assert.AnError,
			wantErr:      badRequest,
			wantStateID:  "old-id",
		},
	} {
		testingT.Run(test.name, func(testingT *testing.T) {
			ctx := env.Set(testingT.Context(), retry.IntervalMsVariable, "1")
			require.True(testingT, retry.IsTransient(ctx, transient))
			resource := &goneAfterDeleteResource{
				deleteErrors: test.deleteErrors,
				readState:    test.readState,
				readError:    test.readError,
				gone:         test.gone,
				waitError:    test.waitErr,
			}
			adapter, err := dresources.NewAdapter(resource, "fake", nil)
			require.NoError(testingT, err)
			db := newEmptyIDDeploymentState(testingT)
			defer finalizeEmptyIDState(testingT, db)
			unit := &DeploymentUnit{ResourceKey: "resources.fakes.foo", Adapter: adapter, MaxWait: maxWaitUnset}
			require.NoError(testingT, db.SaveState(ctx, unit.ResourceKey, "old-id", &emptyIDState{Name: "foo"}, nil))
			entry := &deployplan.PlanEntry{}

			err = unit.Delete(ctx, db, "old-id", entry)

			if test.wantErr != nil {
				require.ErrorIs(testingT, err, test.wantErr)
			} else {
				require.NoError(testingT, err)
			}
			assert.Equal(testingT, test.wantDeleted, entry.Deleted)
			assert.Equal(testingT, test.wantUnbound, entry.Unbound)
			assert.Equal(testingT, test.wantUnboundByParent, entry.UnboundByParent)
			assert.Equal(testingT, len(test.deleteErrors), resource.deleteCalls)
			assert.Equal(testingT, test.wantWaitCalls, resource.waitCalls)
			assert.Equal(testingT, test.wantStateID, db.GetResourceID(unit.ResourceKey))
			assert.Equal(testingT, test.wantPending, pendingDeletion(testingT, db, unit.ResourceKey))
		})
	}
}

func TestRecreateDeleteOutcome(t *testing.T) {
	badRequest := &apierr.APIError{StatusCode: http.StatusBadRequest, ErrorCode: "INVALID_PARAMETER_VALUE", Message: "Path resolution failed"}
	transient := &apierr.APIError{StatusCode: http.StatusGatewayTimeout, ErrorCode: "INJECTED", Message: "transient delete failure"}
	readError := errors.New("read failed")
	waitError := errors.New("wait failed")
	createError := errors.New("create failed")
	tests := []struct {
		name          string
		deleteErrors  []error
		readState     *emptyIDState
		readError     error
		gone          bool
		waitError     error
		createError   error
		wantError     error
		wantDeleted   bool
		wantID        string
		wantPending   bool
		wantWaitCalls int
	}{
		{
			name:          "successful delete",
			deleteErrors:  []error{nil},
			wantDeleted:   true,
			wantID:        "new-id",
			wantWaitCalls: 1,
		},
		{
			name:          "first missing only cleans up state",
			deleteErrors:  []error{apierr.ErrResourceDoesNotExist},
			wantID:        "new-id",
			wantWaitCalls: 1,
		},
		{
			name:          "first error and missing read do not attribute deletion",
			deleteErrors:  []error{badRequest},
			readError:     apierr.ErrResourceDoesNotExist,
			wantID:        "new-id",
			wantWaitCalls: 1,
		},
		{
			name:          "first error and terminal teardown do not attribute deletion",
			deleteErrors:  []error{badRequest},
			readState:     &emptyIDState{Name: "foo"},
			gone:          true,
			wantID:        "new-id",
			wantWaitCalls: 1,
		},
		{
			name:          "missing after an engine retry counts deletion",
			deleteErrors:  []error{transient, apierr.ErrResourceDoesNotExist},
			wantDeleted:   true,
			wantID:        "new-id",
			wantWaitCalls: 1,
		},
		{
			name:          "exhausted engine retries and missing read count deletion",
			deleteErrors:  []error{transient, transient, transient},
			readError:     apierr.ErrResourceDoesNotExist,
			wantDeleted:   true,
			wantID:        "new-id",
			wantWaitCalls: 1,
		},
		{
			name:         "present resource preserves error and state",
			deleteErrors: []error{badRequest},
			readState:    &emptyIDState{Name: "foo"},
			wantError:    badRequest,
			wantID:       "old-id",
		},
		{
			name:         "inconclusive read preserves error and state",
			deleteErrors: []error{badRequest},
			readError:    readError,
			wantError:    badRequest,
			wantID:       "old-id",
		},
		{
			name:          "wait failure leaves deletion incomplete and the entry marked",
			deleteErrors:  []error{nil},
			waitError:     waitError,
			wantError:     waitError,
			wantWaitCalls: 1,
			wantID:        "old-id",
			wantPending:   true,
		},
		{
			name:          "replacement failure preserves completed deletion",
			deleteErrors:  []error{nil},
			createError:   createError,
			wantError:     createError,
			wantDeleted:   true,
			wantWaitCalls: 1,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
			require.True(t, retry.IsTransient(ctx, transient))
			resource := &goneAfterDeleteResource{
				deleteErrors: test.deleteErrors,
				readState:    test.readState,
				readError:    test.readError,
				gone:         test.gone,
				waitError:    test.waitError,
				createError:  test.createError,
			}
			adapter, err := dresources.NewAdapter(resource, "fake", nil)
			require.NoError(t, err)
			db := newEmptyIDDeploymentState(t)
			defer finalizeEmptyIDState(t, db)
			d := &DeploymentUnit{ResourceKey: "resources.fakes.foo", Adapter: adapter, MaxWait: maxWaitUnset}
			require.NoError(t, db.SaveState(ctx, d.ResourceKey, "old-id", &emptyIDState{Name: "foo"}, nil))
			err = d.Recreate(ctx, db, "old-id", &emptyIDState{Name: "bar"})
			if test.wantError != nil {
				require.ErrorIs(t, err, test.wantError)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, test.wantDeleted, d.recreateDeleted)
			assert.Equal(t, len(test.deleteErrors), resource.deleteCalls)
			assert.Equal(t, test.wantWaitCalls, resource.waitCalls)
			assert.Equal(t, test.wantID, db.GetResourceID(d.ResourceKey))
			assert.Equal(t, test.wantPending, pendingDeletion(t, db, d.ResourceKey))
		})
	}
}

// pendingResource is a fake resource whose create reports it pending when pending is set, and
// whose reads count and report it ready, or failed when failed is set.
type pendingResource struct {
	pending bool
	failed  bool
	reads   int
}

func (r *pendingResource) New(client *databricks.WorkspaceClient) any {
	return r
}

func (*pendingResource) PrepareState(input *emptyIDState) *emptyIDState {
	return input
}

func (r *pendingResource) DoRead(ctx context.Context, id string) (*emptyIDState, error) {
	r.reads++
	return &emptyIDState{}, nil
}

func (r *pendingResource) DoCreate(ctx context.Context, newState *emptyIDState) (string, *emptyIDState, error) {
	if r.pending {
		dresources.Pending(ctx)
	}
	return "new-id", nil, nil
}

func (*pendingResource) DoUpdate(ctx context.Context, id string, newState *emptyIDState, entry *dresources.PlanEntry) (*emptyIDState, error) {
	return nil, nil
}

func (r *pendingResource) Status(ctx context.Context, remote *emptyIDState) (dresources.ResourceStatus, error) {
	if r.failed {
		return dresources.StatusFailed, errors.New("it failed")
	}
	return dresources.StatusReady, nil
}

func TestCreateReadsOnlyWhenPending(t *testing.T) {
	for _, pending := range []bool{false, true} {
		t.Run(fmt.Sprintf("pending=%v", pending), func(t *testing.T) {
			r := &pendingResource{pending: pending}
			adapter, err := dresources.NewAdapter(r, "fake", nil)
			require.NoError(t, err)
			db := newEmptyIDDeploymentState(t)
			defer finalizeEmptyIDState(t, db)
			d := &DeploymentUnit{ResourceKey: "resources.fakes.foo", Adapter: adapter, MaxWait: maxWaitUnset}

			require.NoError(t, d.Create(t.Context(), db, &emptyIDState{Name: "foo"}))
			want := 0
			if pending {
				want = 1
			}
			assert.Equal(t, want, r.reads)
		})
	}
}

// An update of a resource the plan found settling waits for it, even when DoUpdate did not report
// it pending, so a failed resource fails its entry and its dependents.
func TestUpdateWaitsWhenSettling(t *testing.T) {
	for _, settling := range []bool{false, true} {
		t.Run(fmt.Sprintf("settling=%v", settling), func(t *testing.T) {
			r := &pendingResource{failed: true}
			adapter, err := dresources.NewAdapter(r, "fake", nil)
			require.NoError(t, err)
			db := newEmptyIDDeploymentState(t)
			defer finalizeEmptyIDState(t, db)
			d := &DeploymentUnit{ResourceKey: "resources.fakes.foo", Adapter: adapter, MaxWait: maxWaitUnset}

			entry := &deployplan.PlanEntry{Action: deployplan.Update, Settling: settling}
			err = d.Update(t.Context(), db, "id", &emptyIDState{Name: "foo"}, entry)
			if settling {
				assert.ErrorContains(t, err, "it failed")
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

// A state-only update for a change the backend already has copies that field from the
// config-derived state and keeps what only the saved state holds, here a job run's trigger
// fingerprint, which the config drops when the trigger is removed.
func TestRecordStateOnlyChangesKeepsStateOnlyFields(t *testing.T) {
	fingerprint := &dresources.JobRunLifecycleState{TriggersState: &resources.JobRunTriggersState{OnBundleDeploy: "v1"}}
	persisted := &dresources.JobRunState{Lifecycle: fingerprint}
	newState := &dresources.JobRunState{ResultState: jobs.RunResultStateSuccess}
	changes := deployplan.Changes{
		"result_state": {Action: deployplan.Update, StateOnly: true, Reason: deployplan.ReasonRemoteAlreadySet},
	}

	got, err := recordStateOnlyChanges(persisted, newState, changes)
	require.NoError(t, err)
	state := got.(*dresources.JobRunState)
	assert.Equal(t, jobs.RunResultStateSuccess, state.ResultState)
	assert.Same(t, fingerprint, state.Lifecycle)
}

// A change below a top-level field copies that whole field: here a job parameter, which copies
// job_parameters and keeps the rest of the saved state.
func TestRecordStateOnlyChangesCopiesTopLevelField(t *testing.T) {
	fingerprint := &dresources.JobRunLifecycleState{TriggersState: &resources.JobRunTriggersState{OnBundleDeploy: "v1"}}
	persisted := &dresources.JobRunState{Lifecycle: fingerprint}
	persisted.JobParameters = map[string]string{"env": "dev", "region": "us"}
	newState := &dresources.JobRunState{}
	newState.JobParameters = map[string]string{"env": "prod", "region": "us"}
	changes := deployplan.Changes{
		"job_parameters['env']": {Action: deployplan.Update, StateOnly: true, Reason: deployplan.ReasonRemoteAlreadySet},
	}

	got, err := recordStateOnlyChanges(persisted, newState, changes)
	require.NoError(t, err)
	state := got.(*dresources.JobRunState)
	assert.Equal(t, map[string]string{"env": "prod", "region": "us"}, state.JobParameters)
	assert.Same(t, fingerprint, state.Lifecycle)
}

// A permissions state is one list, so a change in it records the whole config-derived state.
func TestRecordStateOnlyChangesPermissionsRecordsNewState(t *testing.T) {
	persisted := &dresources.PermissionsState{ObjectID: "/jobs/1", EmbeddedSlice: []dresources.StatePermission{{Level: "CAN_VIEW", GroupName: "users"}}}
	newState := &dresources.PermissionsState{ObjectID: "/jobs/1", EmbeddedSlice: []dresources.StatePermission{{Level: "CAN_MANAGE", GroupName: "users"}}}
	changes := deployplan.Changes{
		"[group_name='users'].level": {Action: deployplan.Update, StateOnly: true, Reason: deployplan.ReasonRemoteAlreadySet},
	}

	got, err := recordStateOnlyChanges(persisted, newState, changes)
	require.NoError(t, err)
	assert.Same(t, newState, got)
}

// pendingDeletion reports whether the latest write of db's entry for key, read from its write-ahead
// log, marks it as pending deletion.
func pendingDeletion(t *testing.T, db *dstate.DeploymentState, key string) bool {
	t.Helper()
	data, err := os.ReadFile(db.Path + ".wal")
	require.NoError(t, err)
	pending := false
	for line := range strings.Lines(string(data)) {
		var entry dstate.WALEntry
		if json.Unmarshal([]byte(line), &entry) != nil || entry.Key != key {
			continue
		}
		pending = entry.Value != nil && entry.Value.DeletionPending
	}
	return pending
}

// A delete that an earlier run sent and did not see finish is only waited for again, and the entry
// is dropped once the wait ends.
func TestDeleteResumesAPendingDeletion(t *testing.T) {
	resource := &goneAfterDeleteResource{}
	adapter, err := dresources.NewAdapter(resource, "fake", nil)
	require.NoError(t, err)
	db := newEmptyIDDeploymentState(t)
	defer finalizeEmptyIDState(t, db)
	unit := &DeploymentUnit{ResourceKey: "resources.fakes.foo", Adapter: adapter, MaxWait: maxWaitUnset}
	require.NoError(t, db.SaveState(t.Context(), unit.ResourceKey, "old-id", &emptyIDState{Name: "foo"}, nil))
	entry := &deployplan.PlanEntry{Settling: true}

	require.NoError(t, unit.Delete(t.Context(), db, "old-id", entry))

	assert.Equal(t, 0, resource.deleteCalls)
	assert.Equal(t, 1, resource.waitCalls)
	assert.False(t, entry.Deleted)
	assert.Empty(t, db.GetResourceID(unit.ResourceKey))
}

// A wait that RESOURCE_MAX_WAIT cuts short fails and keeps the entry, marked, for the next run to
// resume, unless one read finds the resource gone.
func TestDeleteWhoseWaitIsCutShort(t *testing.T) {
	missing := &apierr.APIError{StatusCode: http.StatusNotFound, ErrorCode: "RESOURCE_DOES_NOT_EXIST"}
	for _, test := range []struct {
		name        string
		readError   error
		wantErr     string
		wantStateID string
		wantPending bool
	}{
		{
			name:        "still there",
			wantErr:     "id=old-id is still being deleted; the next deploy or destroy waits for it again",
			wantStateID: "old-id",
			wantPending: true,
		},
		{
			name:        "already gone",
			readError:   missing,
			wantStateID: "",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			resource := &goneAfterDeleteResource{deleteErrors: []error{nil}, readError: test.readError}
			adapter, err := dresources.NewAdapter(resource, "fake", nil)
			require.NoError(t, err)
			db := newEmptyIDDeploymentState(t)
			defer finalizeEmptyIDState(t, db)
			unit := &DeploymentUnit{ResourceKey: "resources.fakes.foo", Adapter: adapter, MaxWait: 0}
			require.NoError(t, db.SaveState(t.Context(), unit.ResourceKey, "old-id", &emptyIDState{Name: "foo"}, nil))
			entry := &deployplan.PlanEntry{}

			err = unit.Delete(t.Context(), db, "old-id", entry)

			if test.wantErr != "" {
				require.EqualError(t, err, test.wantErr)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, 1, resource.deleteCalls)
			assert.Equal(t, 0, resource.waitCalls)
			assert.Equal(t, test.wantErr == "", entry.Deleted)
			assert.Equal(t, test.wantStateID, db.GetResourceID(unit.ResourceKey))
			assert.Equal(t, test.wantPending, pendingDeletion(t, db, unit.ResourceKey))
		})
	}
}

// A deploy after a recreate that did not see the old resource gone waits for it, drops the old
// entry, and creates the new resource without deleting anything.
func TestDeployResumesAPendingRecreate(t *testing.T) {
	resource := &goneAfterDeleteResource{}
	adapter, err := dresources.NewAdapter(resource, "fake", nil)
	require.NoError(t, err)
	db := newEmptyIDDeploymentState(t)
	defer finalizeEmptyIDState(t, db)
	unit := &DeploymentUnit{ResourceKey: "resources.fakes.foo", Adapter: adapter, MaxWait: maxWaitUnset}
	require.NoError(t, db.SaveState(t.Context(), unit.ResourceKey, "old-id", &emptyIDState{Name: "foo"}, nil))
	// What the deploy started with: the entry an interrupted recreate left.
	db.Data.State = map[string]dstate.ResourceEntry{unit.ResourceKey: {ID: "old-id", DeletionPending: true}}

	require.NoError(t, unit.Deploy(t.Context(), db, &emptyIDState{Name: "foo"}, deployplan.Create, &deployplan.PlanEntry{Settling: true}))

	assert.Equal(t, 0, resource.deleteCalls)
	assert.Equal(t, 1, resource.waitCalls)
	assert.Equal(t, "new-id", db.GetResourceID(unit.ResourceKey))
}
