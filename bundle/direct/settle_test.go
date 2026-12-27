package direct

import (
	"context"
	"errors"
	"testing"

	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/databricks-sdk-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// scriptedResource reports, on each read, the next status in reads; a remote's Name is its status.
type scriptedResource struct {
	reads []string
	count int
}

func (r *scriptedResource) New(client *databricks.WorkspaceClient) any {
	return r
}

func (*scriptedResource) PrepareState(input *emptyIDState) *emptyIDState {
	return input
}

func (r *scriptedResource) DoRead(ctx context.Context, id string) (*emptyIDState, error) {
	r.count++
	name := r.reads[0]
	r.reads = r.reads[1:]
	return &emptyIDState{Name: name}, nil
}

func (*scriptedResource) DoCreate(ctx context.Context, newState *emptyIDState) (string, *emptyIDState, error) {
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
