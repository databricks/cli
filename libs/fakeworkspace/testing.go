package fakeworkspace

import "context"

// backendForTesting, when set, starts the backend in place of the one the mode selects.
var backendForTesting func(ctx context.Context, opts BackendOptions) (Backend, error)

// SetBackendForTesting makes Open start backends with start until the returned function is
// called. It lets tests in other packages run commands against a stub. Tests that use it must
// not run in parallel.
func SetBackendForTesting(start func(ctx context.Context, opts BackendOptions) (Backend, error)) (restore func()) {
	prev := backendForTesting
	backendForTesting = start
	return func() { backendForTesting = prev }
}
