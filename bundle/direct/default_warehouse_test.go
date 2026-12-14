package direct

import (
	"context"
	"path/filepath"
	"sync"
	"testing"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/bundle/direct/dstate"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/databricks-sdk-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// warehouseRecordingSecretScope is a fake secret scope resource that records the default warehouse
// ID each of its calls sees in its ctx. It reuses the secret scope state types so that it is a valid
// adapter for the secret_scopes resource type.
type warehouseRecordingSecretScope struct {
	mu    sync.Mutex
	calls map[string]string
}

// New returns the receiver so the test can read the recorded calls.
func (r *warehouseRecordingSecretScope) New(client *databricks.WorkspaceClient) any {
	return r
}

func (r *warehouseRecordingSecretScope) record(ctx context.Context, method, id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls[method+" "+id] = dresources.DefaultWarehouseId(ctx)
}

// reset returns the calls recorded so far and clears them.
func (r *warehouseRecordingSecretScope) reset() map[string]string {
	r.mu.Lock()
	defer r.mu.Unlock()
	calls := r.calls
	r.calls = map[string]string{}
	return calls
}

func (*warehouseRecordingSecretScope) PrepareState(input *resources.SecretScope) *dresources.SecretScopeConfig {
	return &dresources.SecretScopeConfig{
		Scope: input.Name,
	}
}

func (*warehouseRecordingSecretScope) RemapState(remote *dresources.SecretScopeRemote) *dresources.SecretScopeConfig {
	return &dresources.SecretScopeConfig{
		Scope: remote.Scope,
	}
}

func (r *warehouseRecordingSecretScope) DoRead(ctx context.Context, id string) (*dresources.SecretScopeRemote, error) {
	r.record(ctx, "DoRead", id)
	return &dresources.SecretScopeRemote{
		Name:  id,
		Scope: id,
	}, nil
}

func (r *warehouseRecordingSecretScope) DoCreate(ctx context.Context, state *dresources.SecretScopeConfig) (string, *dresources.SecretScopeRemote, error) {
	r.record(ctx, "DoCreate", state.Scope)
	return state.Scope, nil, nil
}

func (r *warehouseRecordingSecretScope) DoDelete(ctx context.Context, id string, _ *dresources.SecretScopeConfig) error {
	r.record(ctx, "DoDelete", id)
	return nil
}

// newWarehouseRecordingBundle returns a deployment bundle whose state holds the secret scopes
// "kept" and "removed", opened for read as the deploy and destroy phases open it for planning.
func newWarehouseRecordingBundle(t *testing.T) (*DeploymentBundle, *warehouseRecordingSecretScope) {
	t.Helper()

	resource := &warehouseRecordingSecretScope{
		calls: map[string]string{},
	}
	adapter, err := dresources.NewAdapter(resource, "secret_scopes", nil)
	require.NoError(t, err)

	path := filepath.Join(t.TempDir(), "resources.json")
	var seed dstate.DeploymentState
	require.NoError(t, seed.Open(t.Context(), path, dstate.WritingFile, dstate.WithRecovery(true), dstate.OpenDmsArgs{}))
	for _, name := range []string{"kept", "removed"} {
		state := &dresources.SecretScopeConfig{
			Scope: name,
		}
		require.NoError(t, seed.SaveState(t.Context(), "resources.secret_scopes."+name, name, state, nil))
	}
	_, err = seed.Finalize(t.Context())
	require.NoError(t, err)

	b := &DeploymentBundle{
		Adapters: map[string]*dresources.Adapter{
			"secret_scopes": adapter,
		},
	}
	require.NoError(t, b.StateDB.Open(t.Context(), path, dstate.ReadingFile, dstate.WithRecovery(true), dstate.OpenDmsArgs{}))
	return b, resource
}

func applyRecordingPlan(t *testing.T, ctx context.Context, b *DeploymentBundle) {
	t.Helper()
	require.NoError(t, b.StateDB.UpgradeToWrite())
	b.Apply(ctx, nil, b.Plan, "user@example.com", false)
	require.False(t, logdiag.HasError(ctx), "%v", logdiag.FlushCollected(ctx))
	_, err := b.StateDB.Finalize(ctx)
	require.NoError(t, err)
}

func newRecordingContext(t *testing.T) context.Context {
	ctx := logdiag.InitContext(t.Context())
	logdiag.SetCollect(ctx, true)
	return ctx
}

// CalculatePlan attaches bundle.default_warehouse_id from the config it plans, overriding any
// warehouse in the caller's ctx; Apply passes the caller's warehouse to every resource call.
func TestDefaultWarehouseIdReachesResourcesOnDeploy(t *testing.T) {
	ctx := newRecordingContext(t)
	b, resource := newWarehouseRecordingBundle(t)

	configRoot, diags := config.LoadFromBytes("databricks.yml", []byte(`
bundle:
  name: test
  default_warehouse_id: from-config
resources:
  secret_scopes:
    kept:
      name: kept
    added:
      name: added
`))
	require.Empty(t, diags)

	_, err := b.CalculatePlan(dresources.WithDefaultWarehouseId(ctx, "from-caller"), nil, configRoot)
	require.NoError(t, err)
	require.False(t, logdiag.HasError(ctx), "%v", logdiag.FlushCollected(ctx))
	assert.Equal(t, map[string]string{
		"DoRead kept":    "from-config",
		"DoRead removed": "from-config",
	}, resource.reset())

	applyRecordingPlan(t, dresources.WithDefaultWarehouseId(ctx, "from-apply"), b)
	assert.Equal(t, map[string]string{
		"DoCreate added":   "from-apply",
		"DoDelete removed": "from-apply",
	}, resource.reset())
}

// Destroy plans without config, so CalculatePlan keeps the warehouse in the caller's ctx.
func TestDefaultWarehouseIdReachesResourcesOnDestroy(t *testing.T) {
	ctx := newRecordingContext(t)
	b, resource := newWarehouseRecordingBundle(t)
	ctx = dresources.WithDefaultWarehouseId(ctx, "from-destroy")

	_, err := b.CalculatePlan(ctx, nil, nil)
	require.NoError(t, err)
	require.False(t, logdiag.HasError(ctx), "%v", logdiag.FlushCollected(ctx))
	assert.Equal(t, map[string]string{
		"DoRead kept":    "from-destroy",
		"DoRead removed": "from-destroy",
	}, resource.reset())

	applyRecordingPlan(t, ctx, b)
	assert.Equal(t, map[string]string{
		"DoDelete kept":    "from-destroy",
		"DoDelete removed": "from-destroy",
	}, resource.reset())
}
