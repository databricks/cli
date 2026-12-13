package fakeworkspace

import (
	"context"
	"fmt"
	"net/http"

	"github.com/databricks/databricks-sdk-go/config"
)

// ResolveIdentity works out which workspace cfg targets, the way a command does outside
// fake workspace mode, without using the network. cfg carries what the command line, the
// bundle and the environment say, and its loaders decide how a profile is found. Only the
// identity leaves this function: a credential the resolution reads is dropped.
func ResolveIdentity(ctx context.Context, cfg *config.Config) (Identity, error) {
	// Both are set before resolving: the SDK otherwise asks the host for its metadata.
	cfg.HostMetadataResolver = func(context.Context, string) (*config.HostMetadata, error) {
		return nil, nil
	}
	cfg.HTTPTransport = refusingTransport{}

	if err := cfg.EnsureResolved(); err != nil {
		return Identity{}, err
	}
	return Identity{
		Host:        cfg.Host,
		WorkspaceID: cfg.WorkspaceID,
		AccountID:   cfg.AccountID,
	}, nil
}

// refusingTransport fails every request, so that resolving a configuration cannot reach the
// network.
type refusingTransport struct{}

func (refusingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return nil, fmt.Errorf("fake workspace mode: refusing %s %s while resolving the workspace", req.Method, req.URL.Host)
}
