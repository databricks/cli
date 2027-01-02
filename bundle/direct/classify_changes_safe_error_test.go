package direct

import (
	"context"
	"errors"
	"testing"

	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/libs/safeerr"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/databricks-sdk-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// remapResource reads a remote type of its own, which RemapState converts; it cannot interpret
// a remote state of another type.
type remapResource struct{ emptyIDResource }

type remapRemote struct {
	Name string `json:"name"`
}

func (*remapResource) New(client *databricks.WorkspaceClient) any {
	return &remapResource{}
}

func (*remapResource) DoRead(ctx context.Context, id string) (*remapRemote, error) {
	return &remapRemote{}, nil
}

func (*remapResource) DoCreate(ctx context.Context, newState *emptyIDState) (string, *remapRemote, error) {
	return "", nil, nil
}

func (*remapResource) DoUpdateWithID(ctx context.Context, id string, newState *emptyIDState, entry *dresources.PlanEntry) (string, *remapRemote, error) {
	return "", nil, nil
}

func (*remapResource) RemapState(remote *remapRemote) *emptyIDState {
	return &emptyIDState{Name: remote.Name}
}

// failingOverrideResource fails to classify every change.
type failingOverrideResource struct{ emptyIDResource }

func (*failingOverrideResource) New(client *databricks.WorkspaceClient) any {
	return &failingOverrideResource{}
}

func (*failingOverrideResource) OverrideChangeDesc(ctx context.Context, path *structpath.PathNode, changedesc *dresources.ChangeDesc, remoteState *emptyIDState) error {
	return errors.New("override failed")
}

type otherState struct {
	Name string `json:"name"`
}

// Each failure of classifyChanges names its step in the safe message, without the resource ID, the
// values compared or the cause, which is not a safeerr error.
func TestClassifyChangesSafeErrors(t *testing.T) {
	const id = "secret-id-123"
	newAdapter := func(t *testing.T, resource any) *dresources.Adapter {
		adapter, err := dresources.NewAdapter(resource, "fake", nil)
		require.NoError(t, err)
		return adapter
	}

	compactAdapter, err := newAdapter(t, (*emptyIDResource)(nil)).WithResourceConfig(&dresources.ResourceLifecycleConfig{HashedFields: []string{"name.nested"}})
	require.NoError(t, err)

	saved := &emptyIDState{Name: "secret-saved"}
	local := &emptyIDState{Name: "secret-local"}

	for _, tt := range []struct {
		name     string
		adapter  *dresources.Adapter
		saved    any
		remote   any
		local    any
		wantSafe string
	}{
		{
			name:     "remap",
			adapter:  newAdapter(t, (*remapResource)(nil)),
			saved:    saved,
			remote:   &otherState{Name: "secret-remote"},
			local:    local,
			wantSafe: "interpreting remote state id=%q: %w",
		},
		{
			name:     "compaction",
			adapter:  compactAdapter,
			saved:    saved,
			remote:   &emptyIDState{Name: "secret-remote"},
			local:    local,
			wantSafe: "compacting remote state id=%q: %w",
		},
		{
			name:     "remote diff",
			adapter:  newAdapter(t, (*emptyIDResource)(nil)),
			saved:    saved,
			remote:   &emptyIDState{Name: "secret-remote"},
			local:    &otherState{Name: "secret-local"},
			wantSafe: "diffing remote state: %w",
		},
		{
			name:     "local diff",
			adapter:  newAdapter(t, (*emptyIDResource)(nil)),
			saved:    &otherState{Name: "secret-saved"},
			local:    local,
			wantSafe: "diffing local state: %w",
		},
		{
			name:     "classification",
			adapter:  newAdapter(t, (*failingOverrideResource)(nil)),
			saved:    saved,
			local:    local,
			wantSafe: "classifying changes: %w",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := classifyChanges(t.Context(), tt.adapter, nil, false, id, tt.saved, tt.remote, tt.local, tt.local, nil)
			require.Error(t, err)
			assert.Equal(t, tt.wantSafe, safeerr.SafeError(err), "error: %s", err)
		})
	}
}
