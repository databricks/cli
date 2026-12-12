package direct

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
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
	"github.com/databricks/databricks-sdk-go/service/catalog"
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

	require.NoError(t, d.Delete(ctx, db, "old-id"))
	assert.Equal(t, 1, resource.deleteCalls)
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
