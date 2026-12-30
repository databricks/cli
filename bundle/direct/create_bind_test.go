package direct

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/bundle/direct/dstate"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// recoverBoundState is the config of recoverBoundResource. Its name is its ID, Size is updated in
// place and Kind is immutable.
type recoverBoundState struct {
	Name string `json:"name"`
	Size int    `json:"size,omitempty"`
	Kind string `json:"kind,omitempty"`
	// UID is the internal ID for a case that sets internal_id_field.
	UID string `json:"uid,omitempty"`
}

// recoverBoundRemote is the resource as the fake backend holds it.
type recoverBoundRemote struct {
	Name      string `json:"name"`
	Size      int    `json:"size,omitempty"`
	Kind      string `json:"kind,omitempty"`
	CreatedAt int64  `json:"created_at,omitempty"`
	CreatedBy string `json:"created_by,omitempty"`
	// State is "deleting" for a resource being deleted, which holds its name, and "creating" for one
	// still being created, whose read leaves out its kind until it is done (as a serving endpoint's
	// read leaves out a config still pending).
	State string `json:"state,omitempty"`
}

// recoverCreateStep is what the backend does with one create request, in turn: err is what the
// request fails with, and applied is the resource the backend holds afterwards, if any. A request
// that succeeds creates the resource from its config.
type recoverCreateStep struct {
	err     error
	applied *recoverBoundRemote
}

// recoverBoundResource is a fake resource that creates by name. Its create requests follow steps,
// and then succeed.
type recoverBoundResource struct {
	backend map[string]*recoverBoundRemote
	steps   []recoverCreateStep
	creates int
	updates int
}

func (r *recoverBoundResource) New(client *databricks.WorkspaceClient) any {
	return r
}

func (*recoverBoundResource) PrepareState(input *recoverBoundState) *recoverBoundState {
	return input
}

func (r *recoverBoundResource) DoRead(ctx context.Context, id string) (*recoverBoundRemote, error) {
	remote, ok := r.backend[id]
	if ok && remote.State == "forbidden" {
		return nil, &apierr.APIError{StatusCode: 403, ErrorCode: "PERMISSION_DENIED", Message: "denied"}
	}
	if ok && remote.State == "canceled-once" {
		// Answered by the next read.
		remote.State = ""
		return nil, &apierr.APIError{StatusCode: 499, ErrorCode: "CANCELLED", Message: "canceled"}
	}
	if !ok {
		return nil, &apierr.APIError{StatusCode: 404, ErrorCode: "RESOURCE_DOES_NOT_EXIST", Message: "not found"}
	}
	read := *remote
	switch remote.State {
	case "creating":
		// The next read finds it created.
		read.Kind = ""
		remote.State = ""
	case "failing":
		// Still being created, with its kind left out, and the next read finds it failed.
		read.State = "creating"
		read.Kind = ""
		remote.State = "failed"
	case "deleting-once":
		// Being deleted, and gone by the next read.
		read.State = "deleting"
		delete(r.backend, id)
	}
	return &read, nil
}

func (r *recoverBoundResource) DoCreate(ctx context.Context, config *recoverBoundState) (string, *recoverBoundRemote, error) {
	r.creates++
	var step recoverCreateStep
	if r.creates <= len(r.steps) {
		step = r.steps[r.creates-1]
	}
	if step.err == nil {
		r.backend[config.Name] = &recoverBoundRemote{Name: config.Name, Size: config.Size, Kind: config.Kind, CreatedAt: time.Now().UnixMilli(), CreatedBy: "me"}
	} else if step.applied != nil {
		r.backend[config.Name] = step.applied
	}
	if step.err != nil {
		return "", nil, step.err
	}
	return config.Name, r.backend[config.Name], nil
}

func (r *recoverBoundResource) DoUpdate(ctx context.Context, id string, config *recoverBoundState, _ *dresources.PlanEntry) (*recoverBoundRemote, error) {
	r.updates++
	remote := r.backend[id]
	remote.Size = config.Size
	return remote, nil
}

func (*recoverBoundResource) RemapState(remote *recoverBoundRemote) *recoverBoundState {
	return &recoverBoundState{Name: remote.Name, Size: remote.Size, Kind: remote.Kind}
}

func (*recoverBoundResource) Status(_ context.Context, remote *recoverBoundRemote) (dresources.ResourceStatus, error) {
	switch remote.State {
	case "deleting":
		return dresources.StatusDeleting, nil
	case "creating", "provisioning":
		// provisioning stays pending, its read showing all of it.
		return dresources.StatusPending, nil
	case "failed":
		return dresources.StatusFailed, errors.New("creating it failed")
	}
	return dresources.StatusReady, nil
}

// TestCreateRecoversByBinding checks the framework's recovery of a create that failed uncertainly:
// the resource found by name is bound when this deployment created it, and then updated to the config.
func TestCreateRecoversByBinding(t *testing.T) {
	gatewayTimeout := &apierr.APIError{StatusCode: 504, ErrorCode: "DEADLINE_EXCEEDED", Message: "gateway timeout"}
	taken := &apierr.APIError{StatusCode: 409, ErrorCode: "ALREADY_EXISTS", Message: "taken"}
	forbidden := &apierr.APIError{StatusCode: 403, ErrorCode: "PERMISSION_DENIED", Message: "forbidden"}
	now := time.Now().UnixMilli()
	for _, tt := range []struct {
		name string
		// stored is the resource the backend holds before the deploy.
		stored *recoverBoundRemote
		steps  []recoverCreateStep
		size   int
		kind   string
		// settleTimeout bounds the wait for a resource being deleted, as settle_timeout does.
		settleTimeout time.Duration
		// zeroCap sets DATABRICKS_BUNDLE_RESOURCE_MAX_WAIT=0: no wait for a resource to settle.
		zeroCap bool
		// staleID records the resource at its name before the deploy, as for one the plan found missing.
		staleID bool
		// internalID sets internal_id_field, and staleUID is the internal ID the stale entry records.
		internalID bool
		staleUID   string
		// noUser leaves the deploying identity unknown.
		noUser bool
		// wantID is the ID recorded in the state, "foo" when empty.
		wantID string

		wantErr     string
		wantCreates int
		wantUpdates int
		// wantSize is the size recorded in the state, 0 when no state is recorded.
		wantSize int
	}{
		{
			name:        "binds a resource created in the window, and updates it to the config",
			stored:      &recoverBoundRemote{Name: "foo", Size: 1, CreatedAt: now, CreatedBy: "me"},
			steps:       []recoverCreateStep{{err: gatewayTimeout}},
			size:        2,
			wantCreates: 1,
			wantUpdates: 1,
			wantSize:    2,
		},
		{
			// As a create that succeeded records it; UC, for one, lowercases a schema's name.
			name:        "records the ID the backend gives the resource it binds",
			stored:      &recoverBoundRemote{Name: "FOO", Size: 2, CreatedAt: now, CreatedBy: "me"},
			steps:       []recoverCreateStep{{err: gatewayTimeout}},
			size:        2,
			wantCreates: 1,
			wantSize:    2,
			wantID:      "FOO",
		},
		{
			name:        "binds without an update when the resource matches the config",
			stored:      &recoverBoundRemote{Name: "foo", Size: 2, CreatedAt: now, CreatedBy: "me"},
			steps:       []recoverCreateStep{{err: gatewayTimeout}},
			size:        2,
			wantCreates: 1,
			wantSize:    2,
		},
		{
			name:        "keeps the create's error for a resource created before the deploy",
			stored:      &recoverBoundRemote{Name: "foo", Size: 1, CreatedAt: now - int64(time.Hour/time.Millisecond), CreatedBy: "me"},
			steps:       []recoverCreateStep{{err: gatewayTimeout}},
			size:        2,
			wantErr:     "foo exists but was not created by this deployment",
			staleID:     true,
			wantCreates: 1,
		},
		{
			name:        "keeps the create's error for a resource created by another identity",
			stored:      &recoverBoundRemote{Name: "foo", Size: 1, CreatedAt: now, CreatedBy: "other"},
			steps:       []recoverCreateStep{{err: gatewayTimeout}},
			size:        2,
			wantErr:     "foo exists but was created by other, not by the deploying identity me",
			staleID:     true,
			wantCreates: 1,
		},
		{
			// An empty creator would match an empty identity: the resource can't be told from another's.
			name:        "keeps the create's error when the deploying identity is not known",
			stored:      &recoverBoundRemote{Name: "foo", Size: 1, CreatedAt: now},
			steps:       []recoverCreateStep{{err: gatewayTimeout}},
			size:        2,
			noUser:      true,
			wantErr:     "gateway timeout",
			wantCreates: 1,
		},
		{
			name:        "keeps the create's error when the update needs a recreate",
			stored:      &recoverBoundRemote{Name: "foo", Kind: "a", CreatedAt: now, CreatedBy: "me"},
			steps:       []recoverCreateStep{{err: gatewayTimeout}},
			kind:        "b",
			wantErr:     "foo exists with kind \"a\" (config: \"b\"), which needs a recreate to match the config, so it is not taken as created by this deployment: gateway timeout",
			staleID:     true,
			wantCreates: 1,
		},
		{
			// Diffed before it settles, the kind its read leaves out would need a recreate.
			name:        "binds a resource still being created once it settles, and updates it to the config",
			stored:      &recoverBoundRemote{Name: "foo", Size: 1, Kind: "a", CreatedAt: now, CreatedBy: "me", State: "creating"},
			steps:       []recoverCreateStep{{err: gatewayTimeout}},
			size:        2,
			kind:        "a",
			wantCreates: 1,
			wantUpdates: 1,
			wantSize:    2,
		},
		{
			// Recorded before the check, it would be taken, and the next deploy would replace it.
			name:        "keeps the create's error when a resource still being created needs a recreate once it settles",
			stored:      &recoverBoundRemote{Name: "foo", Size: 1, Kind: "a", CreatedAt: now, CreatedBy: "me", State: "creating"},
			steps:       []recoverCreateStep{{err: gatewayTimeout}},
			kind:        "b",
			wantErr:     "foo exists with kind \"a\" (config: \"b\"), which needs a recreate to match the config, so it is not taken as created by this deployment: gateway timeout",
			wantCreates: 1,
		},
		{
			// Untracked, it would make every later create fail, and destroy skip it.
			name:        "records a resource still being created that fails to settle",
			stored:      &recoverBoundRemote{Name: "foo", Size: 2, Kind: "a", CreatedAt: now, CreatedBy: "me", State: "failing"},
			steps:       []recoverCreateStep{{err: gatewayTimeout}},
			size:        2,
			kind:        "a",
			wantErr:     "waiting for foo, which a failed create request created: creating it failed",
			wantCreates: 1,
			wantSize:    2,
		},
		{
			// Its kind is left out while it is created, as a serving endpoint's pending config is.
			name:        "records a resource still being created when the cap stops the wait, without the diff",
			stored:      &recoverBoundRemote{Name: "foo", Size: 1, Kind: "a", CreatedAt: now, CreatedBy: "me", State: "creating"},
			steps:       []recoverCreateStep{{err: gatewayTimeout}},
			size:        2,
			kind:        "a",
			zeroCap:     true,
			wantCreates: 1,
			wantSize:    2,
		},
		{
			// Taken, the next deploy would replace it.
			name:        "keeps the create's error when the cap stops the wait for a resource whose read needs a recreate",
			stored:      &recoverBoundRemote{Name: "foo", Size: 1, Kind: "a", CreatedAt: now, CreatedBy: "me", State: "provisioning"},
			steps:       []recoverCreateStep{{err: gatewayTimeout}},
			kind:        "b",
			zeroCap:     true,
			wantErr:     "foo exists with kind \"a\" (config: \"b\"), which needs a recreate to match the config, so it is not taken as created by this deployment: gateway timeout",
			wantCreates: 1,
		},
		{
			// A 499 is not a transient read, but the API answers one it canceled.
			name:        "repeats a lookup canceled with a 499, and binds what it finds",
			stored:      &recoverBoundRemote{Name: "foo", Size: 2, CreatedAt: now, CreatedBy: "me", State: "canceled-once"},
			steps:       []recoverCreateStep{{err: gatewayTimeout}},
			size:        2,
			wantCreates: 1,
			wantSize:    2,
		},
		{
			name:        "keeps the create's error when the lookup fails",
			stored:      &recoverBoundRemote{Name: "foo", State: "forbidden"},
			steps:       []recoverCreateStep{{err: gatewayTimeout}},
			size:        2,
			wantErr:     "gateway timeout",
			wantCreates: 1,
		},
		{
			// The resource there may be the one the create made: the next plan reads it.
			name:        "keeps the entry at the name when the lookup fails",
			stored:      &recoverBoundRemote{Name: "foo", State: "forbidden"},
			steps:       []recoverCreateStep{{err: gatewayTimeout}},
			size:        2,
			staleID:     true,
			wantErr:     "gateway timeout",
			wantCreates: 1,
			wantSize:    1,
		},
		{
			// The first request applied, but the lookup missed it: the repeat's rejection is certain,
			// yet the resource there may be the one this deploy created.
			name:        "keeps the entry at the name when a repeat after a lookup is rejected and the next lookup fails",
			steps:       []recoverCreateStep{{err: gatewayTimeout}, {err: taken, applied: &recoverBoundRemote{Name: "foo", Size: 2, CreatedAt: now, CreatedBy: "me", State: "forbidden"}}},
			size:        2,
			staleID:     true,
			wantErr:     "taken",
			wantCreates: 2,
			wantSize:    1,
		},
		{
			// Rejected for certain: the resource there is someone else's.
			name:        "drops the entry at the name when the create is rejected as existing",
			stored:      &recoverBoundRemote{Name: "foo", Size: 1, CreatedAt: now, CreatedBy: "me"},
			steps:       []recoverCreateStep{{err: taken}},
			size:        2,
			staleID:     true,
			wantErr:     "taken; foo is no longer recorded in the state; if it is this bundle's, run 'bundle deployment bind foo foo' to manage it again",
			wantCreates: 1,
		},
		{
			// An entry recorded before the internal ID was: nothing tells ours from what holds the name.
			name:        "drops the entry at the name without an internal ID when the create is rejected as existing",
			stored:      &recoverBoundRemote{Name: "foo", Size: 1, CreatedAt: now, CreatedBy: "me"},
			steps:       []recoverCreateStep{{err: taken}},
			size:        2,
			staleID:     true,
			internalID:  true,
			wantErr:     "taken; foo is no longer recorded in the state",
			wantCreates: 1,
		},
		{
			name:        "keeps the entry at the name with an internal ID when the create is rejected as existing",
			stored:      &recoverBoundRemote{Name: "foo", Size: 1, CreatedAt: now, CreatedBy: "me"},
			steps:       []recoverCreateStep{{err: taken}},
			size:        2,
			staleID:     true,
			internalID:  true,
			staleUID:    "u1",
			wantErr:     "taken",
			wantCreates: 1,
			wantSize:    1,
		},
		{
			name:        "gives up after retry.MaxRetries repeats of a create whose resource stays missing",
			steps:       []recoverCreateStep{{err: gatewayTimeout}, {err: gatewayTimeout}, {err: gatewayTimeout}, {err: gatewayTimeout}},
			size:        2,
			wantErr:     "gateway timeout",
			wantCreates: retry.MaxRetries + 1,
		},
		{
			// The window starts again at the repeat, as a recreate's create does once the old resource
			// is gone. A resource the same identity created there in the meantime is taken as ours.
			name:        "binds what a repeat after the lookup waited for a deletion created, and updates it to the config",
			stored:      &recoverBoundRemote{Name: "foo", State: "deleting-once"},
			steps:       []recoverCreateStep{{err: gatewayTimeout}, {err: gatewayTimeout, applied: &recoverBoundRemote{Name: "foo", Size: 1, CreatedAt: now, CreatedBy: "me"}}},
			size:        2,
			wantCreates: 2,
			wantUpdates: 1,
			wantSize:    2,
		},
		{
			name:   "gives up after maxNameReleases repeats after the lookup waited for a deletion",
			stored: &recoverBoundRemote{Name: "foo", State: "deleting-once"},
			steps: []recoverCreateStep{
				{err: gatewayTimeout},
				{err: gatewayTimeout, applied: &recoverBoundRemote{Name: "foo", State: "deleting-once"}},
				{err: gatewayTimeout, applied: &recoverBoundRemote{Name: "foo", State: "deleting-once"}},
				{err: gatewayTimeout, applied: &recoverBoundRemote{Name: "foo", State: "deleting-once"}},
				{err: gatewayTimeout, applied: &recoverBoundRemote{Name: "foo", State: "deleting-once"}},
			},
			size:        2,
			wantErr:     "gateway timeout",
			wantCreates: maxNameReleases + 1,
		},
		{
			// A repeat rejected for certain after the name was freed is not looked up, as after
			// waitNameReleased.
			name:        "keeps the error of a repeat after the lookup waited for a deletion, without binding",
			stored:      &recoverBoundRemote{Name: "foo", State: "deleting-once"},
			steps:       []recoverCreateStep{{err: gatewayTimeout}, {err: taken, applied: &recoverBoundRemote{Name: "foo", Size: 1, CreatedAt: now, CreatedBy: "me"}}},
			size:        2,
			wantErr:     "taken",
			wantCreates: 2,
		},
		{
			// A repeat rejected for certain is not looked up, whatever its window would say.
			name:        "keeps the error of a repeat after a deletion freed the name, without a lookup",
			stored:      &recoverBoundRemote{Name: "foo", State: "deleting-once"},
			steps:       []recoverCreateStep{{err: taken}, {err: taken, applied: &recoverBoundRemote{Name: "foo", Size: 1, CreatedAt: now, CreatedBy: "me"}}},
			size:        2,
			wantErr:     "taken",
			wantCreates: 2,
		},
		{
			// The repeats before the deletion freed the name are forgotten with the window: the one
			// after it, rejected for certain, is not looked up.
			name: "keeps the error of a repeat rejected after a deletion that a lookup after a 504 waited for, without binding",
			steps: []recoverCreateStep{
				{err: gatewayTimeout},
				{err: taken, applied: &recoverBoundRemote{Name: "foo", State: "deleting-once"}},
				{err: taken, applied: &recoverBoundRemote{Name: "foo", Size: 1, CreatedAt: now, CreatedBy: "me"}},
			},
			size:        2,
			wantErr:     "taken",
			wantCreates: 3,
		},
		{
			// What holds the name came after the deletion that freed it, so the entry at the name goes,
			// as for a first create rejected as existing.
			name: "drops the entry at the name when a repeat after a deletion that a lookup after a 504 waited for is rejected as existing",
			steps: []recoverCreateStep{
				{err: gatewayTimeout},
				{err: taken, applied: &recoverBoundRemote{Name: "foo", State: "deleting-once"}},
				{err: taken, applied: &recoverBoundRemote{Name: "foo", Size: 1, CreatedAt: now, CreatedBy: "other"}},
			},
			size:        2,
			staleID:     true,
			wantErr:     "taken; foo is no longer recorded in the state",
			wantCreates: 3,
		},
		{
			// A freed name does not forget the earlier repeats: one may have applied, and the entry stays.
			name: "keeps the entry at the name when a repeat after a deletion that a lookup after a 504 waited for is denied",
			steps: []recoverCreateStep{
				{err: gatewayTimeout},
				{err: taken, applied: &recoverBoundRemote{Name: "foo", State: "deleting-once"}},
				{err: forbidden},
			},
			size:        2,
			staleID:     true,
			wantErr:     "forbidden",
			wantCreates: 3,
			wantSize:    1,
		},
		{
			// The repeat after a lookup that found it missing is rejected for another identity's resource.
			name:        "keeps the error of a repeat rejected for another identity's resource, after a 504",
			steps:       []recoverCreateStep{{err: gatewayTimeout}, {err: taken, applied: &recoverBoundRemote{Name: "foo", Size: 1, CreatedAt: now, CreatedBy: "other"}}},
			size:        2,
			staleID:     true,
			wantErr:     "foo exists but was created by other, not by the deploying identity me",
			wantCreates: 2,
		},
		{
			name:        "repeats the create while the resource is missing",
			steps:       []recoverCreateStep{{err: gatewayTimeout}, {err: gatewayTimeout}},
			size:        2,
			wantCreates: 3,
			wantSize:    2,
		},
		{
			name:  "looks again after a repeat that finds the resource taken, and binds it",
			steps: []recoverCreateStep{{err: gatewayTimeout}, {err: taken, applied: &recoverBoundRemote{Name: "foo", Size: 1, CreatedAt: now, CreatedBy: "me"}}},
			size:  2,
			// The first repeat finds the resource, and the update takes it to the config.
			wantCreates: 2,
			wantUpdates: 1,
			wantSize:    2,
		},
		{
			// Without an uncertain write, a first create the name is taken for is not looked up.
			name:        "keeps the error of a first create rejected as taken, without a lookup",
			stored:      &recoverBoundRemote{Name: "foo", Size: 1, CreatedAt: now, CreatedBy: "me"},
			steps:       []recoverCreateStep{{err: taken}},
			size:        2,
			wantErr:     "taken",
			wantCreates: 1,
		},
		{
			name:          "waits for a resource being deleted that holds the name, and gives up after settle_timeout",
			stored:        &recoverBoundRemote{Name: "foo", State: "deleting", CreatedAt: now, CreatedBy: "me"},
			steps:         []recoverCreateStep{{err: gatewayTimeout}},
			size:          2,
			settleTimeout: 300 * time.Millisecond,
			wantErr:       "to be deleted",
			wantCreates:   1,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
			if !tt.noUser {
				ctx = dresources.WithCurrentUser(ctx, "me")
			}
			r := &recoverBoundResource{backend: map[string]*recoverBoundRemote{}, steps: tt.steps}
			if tt.stored != nil {
				r.backend["foo"] = tt.stored
			}
			adapter, err := dresources.NewAdapter(r, "fake", nil)
			require.NoError(t, err)
			cfg := *adapter.ResourceConfig()
			cfg.NameField = "name"
			cfg.ProvidedIDFields = []dresources.FieldRule{{Field: mustParsePattern(t, "name"), Reason: "id_field"}}
			cfg.CreateTimeField = "created_at"
			cfg.CreatorField = "created_by"
			cfg.SettleTimeout = tt.settleTimeout
			cfg.RecreateOnChanges = []dresources.FieldRule{{Field: mustParsePattern(t, "kind"), Reason: "immutable"}}
			if tt.internalID {
				cfg.InternalIDField = "uid"
			}
			adapter, err = adapter.WithResourceConfig(&cfg)
			require.NoError(t, err)
			path := filepath.Join(t.TempDir(), "resources.json")
			d := &DeploymentUnit{ResourceKey: "resources.fakes.foo", Adapter: adapter, MaxWait: maxWaitUnset}
			if tt.staleID {
				// Recorded by an earlier deploy: the deploy reads the entry's state as it opened it.
				earlier := &dstate.DeploymentState{}
				require.NoError(t, earlier.Open(t.Context(), path, dstate.WritingFile, dstate.WithRecovery(true), dstate.OpenDmsArgs{}))
				require.NoError(t, earlier.SaveState(t.Context(), d.ResourceKey, "foo", &recoverBoundState{Name: "foo", Size: 1, UID: tt.staleUID}, nil))
				finalizeEmptyIDState(t, earlier)
			}
			db := &dstate.DeploymentState{}
			require.NoError(t, db.Open(t.Context(), path, dstate.WritingFile, dstate.WithRecovery(true), dstate.OpenDmsArgs{}))
			if tt.zeroCap {
				d.MaxWait = 0
			}

			err = d.Create(ctx, db, &recoverBoundState{Name: "foo", Size: tt.size, Kind: tt.kind})
			if tt.wantErr != "" {
				assert.ErrorContains(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tt.wantCreates, r.creates, "creates")
			assert.Equal(t, tt.wantUpdates, r.updates, "updates")

			finalizeEmptyIDState(t, db)
			saved := &dstate.DeploymentState{}
			require.NoError(t, saved.Open(t.Context(), path, dstate.ReadingFile, dstate.WithRecovery(false), dstate.OpenDmsArgs{}))
			entry, ok := saved.GetResourceEntry(d.ResourceKey)
			if tt.wantSize == 0 {
				assert.False(t, ok, "no state is recorded")
				return
			}
			require.True(t, ok)
			assert.Equal(t, cmp.Or(tt.wantID, "foo"), entry.ID)
			var recorded recoverBoundState
			require.NoError(t, json.Unmarshal(entry.State, &recorded))
			assert.Equal(t, tt.wantSize, recorded.Size)
		})
	}
}

func mustParsePattern(t *testing.T, s string) *structpath.PatternNode {
	t.Helper()
	p, err := structpath.ParsePattern(s)
	require.NoError(t, err)
	return p
}

// After the lookup waited for a deletion, the create is repeated after a pause, as after
// waitNameReleased: the backend can hold a name briefly after the resource is gone.
func TestCreateBacksOffAfterTheLookupWaitedForADeletion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		gatewayTimeout := &apierr.APIError{StatusCode: 504, ErrorCode: "DEADLINE_EXCEEDED", Message: "gateway timeout"}
		r := &recoverBoundResource{
			backend: map[string]*recoverBoundRemote{"foo": {Name: "foo", State: "deleting-once"}},
			steps:   []recoverCreateStep{{err: gatewayTimeout}},
		}
		adapter, err := dresources.NewAdapter(r, "fake", nil)
		require.NoError(t, err)
		cfg := *adapter.ResourceConfig()
		cfg.NameField = "name"
		cfg.ProvidedIDFields = []dresources.FieldRule{{Field: mustParsePattern(t, "name"), Reason: "id_field"}}
		cfg.CreateTimeField = "created_at"
		adapter, err = adapter.WithResourceConfig(&cfg)
		require.NoError(t, err)
		db := &dstate.DeploymentState{}
		require.NoError(t, db.Open(t.Context(), filepath.Join(t.TempDir(), "resources.json"), dstate.WritingFile, dstate.WithRecovery(true), dstate.OpenDmsArgs{}))
		// Closes the state file, which Windows does not let the temporary directory's cleanup remove.
		defer finalizeEmptyIDState(t, db)
		d := &DeploymentUnit{ResourceKey: "resources.fakes.foo", Adapter: adapter, MaxWait: maxWaitUnset}

		start := time.Now()
		require.NoError(t, d.Create(t.Context(), db, &recoverBoundState{Name: "foo"}))
		assert.GreaterOrEqual(t, time.Since(start), time.Second)
		assert.Equal(t, 2, r.creates)
	})
}

// After a deletion freed the name, the window starts at the repeat: a resource created after the
// first create request, but more than createTimeSkew before the repeat, is not this deploy's.
func TestCreateRefusesWhatPrecedesTheRepeatAfterADeletion(t *testing.T) {
	gatewayTimeout := &apierr.APIError{StatusCode: 504, ErrorCode: "DEADLINE_EXCEEDED", Message: "gateway timeout"}
	taken := &apierr.APIError{StatusCode: 409, ErrorCode: "ALREADY_EXISTS", Message: "taken"}
	for _, tt := range []struct {
		name string
		// first is the error of the first create, whose handling waits for the deletion.
		first error
	}{
		{name: "the lookup waited for the deletion", first: gatewayTimeout},
		{name: "a rejection waited for the deletion", first: taken},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				testRefusesWhatPrecedesTheRepeat(t, tt.first)
			})
		})
	}
}

func testRefusesWhatPrecedesTheRepeat(t *testing.T, first error) {
	// The pause before the repeat outlasts createTimeSkew.
	ctx := dresources.WithCurrentUser(env.Set(t.Context(), retry.IntervalMsVariable, "120000"), "me")
	gatewayTimeout := &apierr.APIError{StatusCode: 504, ErrorCode: "DEADLINE_EXCEEDED", Message: "gateway timeout"}
	early := &recoverBoundRemote{Name: "foo", Size: 1, CreatedAt: time.Now().Add(time.Second).UnixMilli(), CreatedBy: "me"}
	r := &recoverBoundResource{
		backend: map[string]*recoverBoundRemote{"foo": {Name: "foo", State: "deleting-once"}},
		steps:   []recoverCreateStep{{err: first}, {err: gatewayTimeout, applied: early}},
	}
	adapter, err := dresources.NewAdapter(r, "fake", nil)
	require.NoError(t, err)
	cfg := *adapter.ResourceConfig()
	cfg.NameField = "name"
	cfg.ProvidedIDFields = []dresources.FieldRule{{Field: mustParsePattern(t, "name"), Reason: "id_field"}}
	cfg.CreateTimeField = "created_at"
	cfg.CreatorField = "created_by"
	adapter, err = adapter.WithResourceConfig(&cfg)
	require.NoError(t, err)
	db := &dstate.DeploymentState{}
	require.NoError(t, db.Open(t.Context(), filepath.Join(t.TempDir(), "resources.json"), dstate.WritingFile, dstate.WithRecovery(true), dstate.OpenDmsArgs{}))
	// Closes the state file, which Windows does not let the temporary directory's cleanup remove.
	defer finalizeEmptyIDState(t, db)
	d := &DeploymentUnit{ResourceKey: "resources.fakes.foo", Adapter: adapter, MaxWait: maxWaitUnset}

	err = d.Create(ctx, db, &recoverBoundState{Name: "foo", Size: 2})
	assert.ErrorContains(t, err, "foo exists but was not created by this deployment")
	assert.Equal(t, 2, r.creates)
	assert.Equal(t, 0, r.updates)
}
