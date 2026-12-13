package fakeworkspace

import (
	"context"
	"errors"
)

// newInternalBackend starts the fake built into the CLI.
func newInternalBackend(ctx context.Context, opts BackendOptions) (Backend, error) {
	return nil, errors.New("the built-in fake workspace is not implemented yet")
}
