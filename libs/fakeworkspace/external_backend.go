package fakeworkspace

import (
	"context"
	"fmt"
)

// newExternalBackend connects to a fake that runs outside the CLI.
func newExternalBackend(ctx context.Context, opts BackendOptions) (Backend, error) {
	return nil, fmt.Errorf("%s=%s: external fake workspaces are not supported yet", EnvVar, opts.Name)
}
