package dresources

import (
	"context"
	"testing"

	"github.com/databricks/databricks-sdk-go"
	"github.com/stretchr/testify/require"
)

// leftoverWaitResource still defines a hook that DoCreate replaced; its wait would be skipped.
type leftoverWaitResource struct{}

type leftoverWaitState struct {
	Name string `json:"name"`
}

func (*leftoverWaitResource) New(client *databricks.WorkspaceClient) any {
	return &leftoverWaitResource{}
}

func (*leftoverWaitResource) PrepareState(input *leftoverWaitState) *leftoverWaitState { return input }

func (*leftoverWaitResource) DoRead(ctx context.Context, id string) (*leftoverWaitState, error) {
	return &leftoverWaitState{}, nil
}

func (*leftoverWaitResource) DoCreate(ctx context.Context, _ *StateSaver, newState *leftoverWaitState) (string, *leftoverWaitState, error) {
	return "id", nil, nil
}

func (*leftoverWaitResource) DoDelete(ctx context.Context, id string, _ *leftoverWaitState) error {
	return nil
}

func (*leftoverWaitResource) WaitAfterCreate(ctx context.Context, id string, _ *leftoverWaitState) (*leftoverWaitState, error) {
	return nil, nil
}

func TestAdapterRejectsWaitAfterCreate(t *testing.T) {
	_, err := NewAdapter((*leftoverWaitResource)(nil), "fake", nil)
	require.ErrorContains(t, err, "unexpected method WaitAfterCreate")
}
