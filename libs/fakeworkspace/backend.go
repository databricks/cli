package fakeworkspace

import (
	"context"
	"net/http"
)

// DefaultHost is the workspace a fake stands in for when nothing names one. The name is
// reserved (RFC 6761), so a request that escapes the fake cannot reach anything.
const DefaultHost = "https://fake-workspace.test"

// Identity is the workspace a fake stands in for.
type Identity struct {
	// Host is the URL of the workspace the command targets.
	Host string

	WorkspaceID string
	AccountID   string

	// ServicePrincipal is the application ID of the service principal the command
	// authenticates as, or "" for a user or when the configuration does not say.
	ServicePrincipal string
}

// Backend answers the API requests addressed to one workspace.
type Backend interface {
	// RoundTrip answers a request without contacting the workspace it is addressed to.
	http.RoundTripper

	// Close stores what the fake keeps for the next command and releases its resources.
	Close(ctx context.Context) error
}

// BackendOptions is what a backend is started with.
type BackendOptions struct {
	// Name is the mode's name: InternalName or the name of an external fake.
	Name string

	Identity Identity

	// Dir is where the backend keeps its state for this identity. It may not exist yet.
	Dir string
}

func newBackend(ctx context.Context, opts BackendOptions) (Backend, error) {
	if opts.Name == InternalName {
		return newInternalBackend(ctx, opts)
	}
	return newExternalBackend(ctx, opts)
}
