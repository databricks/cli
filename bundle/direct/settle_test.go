package direct

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// scriptedResource reports, on each read, the next status in reads; a remote's Name is its status,
// and "gone" reads as not found.
type scriptedResource struct {
	reads []string
	count int
	// createErrs are what the creates return, in turn; a create past them succeeds.
	createErrs []error
	creates    int
}

func (r *scriptedResource) New(client *databricks.WorkspaceClient) any {
	return r
}

func (*scriptedResource) PrepareState(input *emptyIDState) *emptyIDState {
	return input
}

func (r *scriptedResource) DoRead(ctx context.Context, id string) (*emptyIDState, error) {
	r.count++
	// The last read repeats, for a resource that stays in that state.
	name := r.reads[0]
	if len(r.reads) > 1 {
		r.reads = r.reads[1:]
	}
	if name == "gone" {
		return nil, &apierr.APIError{StatusCode: 404, ErrorCode: "RESOURCE_DOES_NOT_EXIST", Message: "gone"}
	}
	if name == "denied" {
		return nil, &apierr.APIError{StatusCode: 403, ErrorCode: "PERMISSION_DENIED", Message: "denied"}
	}
	return &emptyIDState{Name: name}, nil
}

func (r *scriptedResource) DoCreate(ctx context.Context, newState *emptyIDState) (string, *emptyIDState, error) {
	r.creates++
	if r.creates <= len(r.createErrs) {
		return "", nil, r.createErrs[r.creates-1]
	}
	return "id", nil, nil
}

func (*scriptedResource) Status(ctx context.Context, remote *emptyIDState) (dresources.ResourceStatus, error) {
	switch remote.Name {
	case "pending":
		return dresources.StatusPending, nil
	case "failed":
		return dresources.StatusFailed, errors.New("it failed")
	case "deleting":
		return dresources.StatusDeleting, nil
	}
	return dresources.StatusReady, nil
}

func TestSettle(t *testing.T) {
	for _, tt := range []struct {
		name      string
		known     string
		reads     []string
		zeroCap   bool
		wantReads int
		wantErr   string
		// wantWaited is whether settle reports that it waited: false only when MaxWait skipped it.
		wantWaited bool
	}{
		{name: "known ready", known: "ready", wantWaited: true},
		{name: "known pending, then ready", known: "pending", reads: []string{"ready"}, wantReads: 1, wantWaited: true},
		{name: "read until ready", reads: []string{"pending", "ready"}, wantReads: 2, wantWaited: true},
		{name: "failed halts", reads: []string{"pending", "failed"}, wantReads: 2, wantErr: "it failed"},
		{name: "deleting halts", reads: []string{"deleting"}, wantReads: 1, wantErr: "it is being deleted"},
		{name: "zero cap skips", reads: []string{"pending"}, zeroCap: true},
		// A failure already in hand is reported, though the zero cap skips the reads.
		{name: "known failure with a zero cap", known: "failed", zeroCap: true, wantErr: "it failed"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			// The poll waits between reads, so the cases run side by side.
			t.Parallel()
			r := &scriptedResource{reads: tt.reads}
			adapter, err := dresources.NewAdapter(r, "fake", nil)
			require.NoError(t, err)
			d := &DeploymentUnit{ResourceKey: "resources.fakes.foo", Adapter: adapter, MaxWait: maxWaitUnset}
			if tt.zeroCap {
				d.MaxWait = 0
			}

			var known any
			if tt.known != "" {
				known = &emptyIDState{Name: tt.known}
			}
			_, waited, err := d.settle(t.Context(), "id", known, "resources.fakes.foo")
			if tt.wantErr != "" {
				assert.ErrorContains(t, err, tt.wantErr)
			} else {
				assert.NoError(t, err)
			}
			assert.Equal(t, tt.wantWaited, waited)
			assert.Equal(t, tt.wantReads, r.count)
		})
	}
}

// A resource that reports pending must have a Status, or there is nothing to wait for.
func TestSettleWithoutStatus(t *testing.T) {
	adapter, err := dresources.NewAdapter((*emptyIDResource)(nil), "fake", nil)
	require.NoError(t, err)
	d := &DeploymentUnit{ResourceKey: "resources.fakes.foo", Adapter: adapter, MaxWait: maxWaitUnset}
	_, _, err = d.settle(t.Context(), "id", nil, "resources.fakes.foo")
	assert.ErrorContains(t, err, "has no Status")
}

// A create of a resource whose old one is being deleted waits until it is gone, or no longer
// deleting, so the create has the name to itself.
func TestWaitDeleted(t *testing.T) {
	for _, tt := range []struct {
		name      string
		reads     []string
		zeroCap   bool
		wantReads int
	}{
		{name: "until gone", reads: []string{"deleting", "gone"}, wantReads: 2},
		{name: "until no longer deleting", reads: []string{"deleting", "ready"}, wantReads: 2},
		{name: "already gone", reads: []string{"gone"}, wantReads: 1},
		// The create after it would only fail without the wait, so a zero cap does not skip it.
		{name: "zero cap still waits", reads: []string{"deleting", "gone"}, zeroCap: true, wantReads: 2},
	} {
		t.Run(tt.name, func(t *testing.T) {
			// The poll waits between reads, so the cases run side by side.
			t.Parallel()
			r := &scriptedResource{reads: tt.reads}
			adapter, err := dresources.NewAdapter(r, "fake", nil)
			require.NoError(t, err)
			d := &DeploymentUnit{ResourceKey: "resources.fakes.foo", Adapter: adapter, MaxWait: maxWaitUnset}
			if tt.zeroCap {
				d.MaxWait = 0
			}
			require.NoError(t, d.waitDeleted(t.Context(), "id"))
			assert.Equal(t, tt.wantReads, r.count)
		})
	}
}

// A create the plan marks settling found the old resource being deleted: the deploy waits for it
// to be gone before it creates the new one, which needs the name.
func TestCreateWaitsForDeletionThePlanFound(t *testing.T) {
	r := &scriptedResource{reads: []string{"deleting", "gone"}}
	adapter, err := dresources.NewAdapter(r, "fake", nil)
	require.NoError(t, err)
	db := newEmptyIDDeploymentState(t)
	defer finalizeEmptyIDState(t, db)
	d := &DeploymentUnit{ResourceKey: "resources.fakes.foo", Adapter: adapter, MaxWait: maxWaitUnset}
	require.NoError(t, db.SaveState(t.Context(), d.ResourceKey, "old-id", &emptyIDState{Name: "foo"}, nil))

	entry := &deployplan.PlanEntry{Action: deployplan.Create, Settling: true}
	require.NoError(t, d.Deploy(t.Context(), db, &emptyIDState{Name: "foo"}, deployplan.Create, entry))
	assert.Equal(t, 2, r.count)
	assert.Equal(t, "id", db.GetResourceID(d.ResourceKey))
}

// After the deletion the plan found, the backend can hold the name for a moment: a create rejected
// again after a repeat is repeated again.
func TestCreateRepeatsAfterTheDeletionThePlanFound(t *testing.T) {
	ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
	taken := &apierr.APIError{StatusCode: 409, ErrorCode: "ALREADY_EXISTS", Message: "taken"}
	r := &scriptedResource{reads: []string{"deleting", "gone"}, createErrs: []error{taken, taken}}
	adapter, err := dresources.NewAdapter(r, "fake", nil)
	require.NoError(t, err)
	cfg := *adapter.ResourceConfig()
	cfg.NameField = "name"
	cfg.ProvidedIDFields = []dresources.FieldRule{{Field: mustParsePattern(t, "name"), Reason: "id_field"}}
	adapter, err = adapter.WithResourceConfig(&cfg)
	require.NoError(t, err)
	db := newEmptyIDDeploymentState(t)
	defer finalizeEmptyIDState(t, db)
	d := &DeploymentUnit{ResourceKey: "resources.fakes.foo", Adapter: adapter, MaxWait: maxWaitUnset}
	require.NoError(t, db.SaveState(t.Context(), d.ResourceKey, "FOO", &emptyIDState{Name: "foo"}, nil))

	entry := &deployplan.PlanEntry{Action: deployplan.Create, Settling: true}
	require.NoError(t, d.Deploy(ctx, db, &emptyIDState{Name: "foo"}, deployplan.Create, entry))
	assert.Equal(t, 3, r.creates)
}

// A deletion the plan found at another name, as of a resource moved to another schema, never held
// the name being created: a read there that finds nothing is worth one repeat only.
func TestCreateRepeatsOnceAfterADeletionThePlanFoundElsewhere(t *testing.T) {
	ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
	taken := &apierr.APIError{StatusCode: 409, ErrorCode: "ALREADY_EXISTS", Message: "taken"}
	r := &scriptedResource{reads: []string{"deleting", "gone"}, createErrs: []error{taken, taken}}
	adapter, err := dresources.NewAdapter(r, "fake", nil)
	require.NoError(t, err)
	cfg := *adapter.ResourceConfig()
	cfg.NameField = "name"
	cfg.ProvidedIDFields = []dresources.FieldRule{{Field: mustParsePattern(t, "name"), Reason: "id_field"}}
	adapter, err = adapter.WithResourceConfig(&cfg)
	require.NoError(t, err)
	db := newEmptyIDDeploymentState(t)
	defer finalizeEmptyIDState(t, db)
	d := &DeploymentUnit{ResourceKey: "resources.fakes.foo", Adapter: adapter, MaxWait: maxWaitUnset}
	require.NoError(t, db.SaveState(t.Context(), d.ResourceKey, "old", &emptyIDState{Name: "old"}, nil))

	entry := &deployplan.PlanEntry{Action: deployplan.Create, Settling: true}
	err = d.Deploy(ctx, db, &emptyIDState{Name: "foo"}, deployplan.Create, entry)
	assert.ErrorContains(t, err, "taken")
	assert.Equal(t, 2, r.creates)
}

// settle_timeout bounds a settle, unless DATABRICKS_BUNDLE_RESOURCE_MAX_WAIT is set: then the cap
// does, also when it allows more than settle_timeout. The resource settles on its second read,
// about a second in, after settle_timeout has run out.
func TestSettleTimeout(t *testing.T) {
	for _, tt := range []struct {
		name    string
		maxWait time.Duration
		wantErr bool
	}{
		{name: "settle_timeout runs out", maxWait: maxWaitUnset, wantErr: true},
		{name: "max wait allows more", maxWait: 10 * time.Second},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := &scriptedResource{reads: []string{"pending", "ready"}}
			adapter, err := dresources.NewAdapter(r, "fake", nil)
			require.NoError(t, err)
			cfg := *adapter.ResourceConfig()
			cfg.SettleTimeout = 500 * time.Millisecond
			adapter, err = adapter.WithResourceConfig(&cfg)
			require.NoError(t, err)
			d := &DeploymentUnit{ResourceKey: "resources.fakes.foo", Adapter: adapter, MaxWait: tt.maxWait}

			_, _, err = d.settle(t.Context(), "id", nil, "its creation")
			if tt.wantErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

// A state-only update of a resource the plan found settling reads it fresh: a saved plan's remote
// state can be old, and the resource may have recovered since. Only a zero cap, which skips the
// reads, checks the plan's remote state for a failure.
func TestWaitSettledReadsFreshUnlessTheCapIsZero(t *testing.T) {
	for _, tt := range []struct {
		name      string
		zeroCap   bool
		wantErr   string
		wantReads int
	}{
		{
			name:      "recovered since the plan",
			wantReads: 1,
		},
		{
			name:    "zero cap",
			zeroCap: true,
			wantErr: "it failed",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := &scriptedResource{reads: []string{"ready"}}
			adapter, err := dresources.NewAdapter(r, "fake", nil)
			require.NoError(t, err)
			d := &DeploymentUnit{ResourceKey: "resources.fakes.foo", Adapter: adapter, MaxWait: maxWaitUnset}
			if tt.zeroCap {
				d.MaxWait = 0
			}
			err = d.waitSettled(t.Context(), "id", &emptyIDState{Name: "failed"})
			if tt.wantErr != "" {
				assert.ErrorContains(t, err, tt.wantErr)
			} else {
				assert.NoError(t, err)
			}
			assert.Equal(t, tt.wantReads, r.count)
		})
	}
}

// A create rejected because the name is taken is repeated once a resource being deleted that holds
// the name is gone; a resource that holds it otherwise leaves the rejection as the result.
func TestCreateWaitsForADeletingResourceThatHoldsTheName(t *testing.T) {
	taken := &apierr.APIError{StatusCode: 409, ErrorCode: "ALREADY_EXISTS", Message: "taken"}
	for _, tt := range []struct {
		name          string
		reads         []string
		createErrs    []error
		settleTimeout time.Duration
		// zeroCap sets DATABRICKS_BUNDLE_RESOURCE_MAX_WAIT=0, which does not cap this wait: a create
		// that skipped it would only fail.
		zeroCap     bool
		wantCreates int
		wantReads   int
		wantErr     string
	}{
		{
			name:        "held while deleting",
			reads:       []string{"deleting", "deleting", "gone"},
			createErrs:  []error{taken},
			wantCreates: 2,
			wantReads:   3,
		},
		{
			name:        "gone by the read",
			reads:       []string{"gone"},
			createErrs:  []error{taken},
			wantCreates: 2,
			wantReads:   1,
		},
		{
			name:        "held by a resource that stays",
			reads:       []string{"ready"},
			createErrs:  []error{taken},
			wantCreates: 1,
			wantReads:   1,
			wantErr:     "taken",
		},
		{
			// The wait's error says why the create failed, not the rejection.
			name:          "deletion outlasts settle_timeout",
			reads:         []string{"deleting"},
			createErrs:    []error{taken},
			settleTimeout: 300 * time.Millisecond,
			wantCreates:   1,
			wantErr:       "to be deleted",
		},
		{
			name:        "held while deleting, with a zero cap",
			reads:       []string{"deleting", "deleting", "gone"},
			createErrs:  []error{taken},
			zeroCap:     true,
			wantCreates: 2,
			wantReads:   3,
		},
		{
			// The read decides only whether to repeat the create: its error is not the result.
			name:        "read denied",
			reads:       []string{"denied"},
			createErrs:  []error{taken},
			wantCreates: 1,
			wantReads:   1,
			wantErr:     "taken",
		},
		{
			// What holds the name may be no resource of this kind, as a table holds a volume's name:
			// without a deletion this unit waited for, a read that finds nothing is worth one repeat.
			name:        "gone again without a deletion it waited for",
			reads:       []string{"gone"},
			createErrs:  []error{taken, taken},
			wantCreates: 2,
			wantReads:   2,
			wantErr:     "taken",
		},
		{
			// The backend can hold a name for a moment after a deletion this unit waited for.
			name:        "held for a moment after a deletion it waited for",
			reads:       []string{"deleting", "gone"},
			createErrs:  []error{taken, taken},
			wantCreates: 3,
		},
		{
			// The backend can hold a name briefly after the resource is gone, but not forever.
			name:        "repeats are bounded",
			reads:       []string{"deleting", "gone"},
			createErrs:  []error{taken, taken, taken, taken, taken},
			wantCreates: 1 + maxNameReleases,
			wantErr:     "taken",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
			r := &scriptedResource{reads: tt.reads, createErrs: tt.createErrs}
			adapter, err := dresources.NewAdapter(r, "fake", nil)
			require.NoError(t, err)
			cfg := *adapter.ResourceConfig()
			cfg.NameField = "name"
			cfg.ProvidedIDFields = []dresources.FieldRule{{Field: mustParsePattern(t, "name"), Reason: "id_field"}}
			cfg.SettleTimeout = tt.settleTimeout
			adapter, err = adapter.WithResourceConfig(&cfg)
			require.NoError(t, err)
			db := newEmptyIDDeploymentState(t)
			defer finalizeEmptyIDState(t, db)
			d := &DeploymentUnit{ResourceKey: "resources.fakes.foo", Adapter: adapter, MaxWait: maxWaitUnset}
			if tt.zeroCap {
				d.MaxWait = 0
			}

			err = d.Create(ctx, db, &emptyIDState{Name: "foo"})
			if tt.wantErr != "" {
				assert.ErrorContains(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tt.wantCreates, r.creates)
			if tt.wantReads > 0 {
				assert.Equal(t, tt.wantReads, r.count)
			}
		})
	}
}

// The repeats after a name release back off: the backend can hold a name for a moment after a
// deletion. Two repeats pause 1s and then 2s.
func TestCreateBacksOffAfterANameRelease(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		taken := &apierr.APIError{StatusCode: 409, ErrorCode: "ALREADY_EXISTS", Message: "taken"}
		r := &scriptedResource{reads: []string{"deleting", "gone"}, createErrs: []error{taken, taken}}
		adapter, err := dresources.NewAdapter(r, "fake", nil)
		require.NoError(t, err)
		cfg := *adapter.ResourceConfig()
		cfg.NameField = "name"
		cfg.ProvidedIDFields = []dresources.FieldRule{{Field: mustParsePattern(t, "name"), Reason: "id_field"}}
		adapter, err = adapter.WithResourceConfig(&cfg)
		require.NoError(t, err)
		db := newEmptyIDDeploymentState(t)
		defer finalizeEmptyIDState(t, db)
		d := &DeploymentUnit{ResourceKey: "resources.fakes.foo", Adapter: adapter, MaxWait: maxWaitUnset}

		start := time.Now()
		require.NoError(t, d.Create(t.Context(), db, &emptyIDState{Name: "foo"}))
		assert.Equal(t, 3*time.Second, time.Since(start))
		assert.Equal(t, 3, r.creates)
	})
}
