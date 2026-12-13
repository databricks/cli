package fakeworkspace

import (
	"context"
	"fmt"
	"net/http"

	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/testserver"
)

// internalBackend is the fake built into the CLI: the CLI's test server, run in this process.
type internalBackend struct {
	server *testserver.Embedded
	dir    string
}

// newInternalBackend starts the fake built into the CLI.
func newInternalBackend(ctx context.Context, opts BackendOptions) (Backend, error) {
	server, err := testserver.NewEmbedded(ctx, testserver.EmbeddedOptions{
		Host:        opts.Identity.Host,
		WorkspaceID: opts.Identity.WorkspaceID,
		Logf: func(format string, args ...any) {
			log.Debugf(ctx, "fake workspace: "+format, args...)
		},
	})
	if err != nil {
		return nil, err
	}
	if _, err := testserver.LoadWorld(server.Workspace(), opts.Dir); err != nil {
		server.Close()
		return nil, fmt.Errorf("loading the fake workspace from %s: %w", opts.Dir, err)
	}
	setSessionUser(server.Workspace(), opts.Identity)
	return &internalBackend{server: server, dir: opts.Dir}, nil
}

// InternalWorkspace returns the workspace the built-in fake serves to s, or nil when s is nil
// or another fake answers it.
func InternalWorkspace(s *Session) *testserver.FakeWorkspace {
	if s == nil {
		return nil
	}
	b, ok := s.backend.(*internalBackend)
	if !ok {
		return nil
	}
	return b.server.Workspace()
}

func (b *internalBackend) RoundTrip(req *http.Request) (*http.Response, error) {
	return b.server.RoundTrip(req)
}

// Close saves the workspace for the next command, then releases what the server holds.
func (b *internalBackend) Close(ctx context.Context) error {
	b.server.Stop()
	err := testserver.SaveWorld(b.server.Workspace(), b.dir)
	b.server.Close()
	if err != nil {
		return fmt.Errorf("saving the fake workspace to %s: %w", b.dir, err)
	}
	return nil
}
