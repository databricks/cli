package fakeworkspace

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/databricks/databricks-sdk-go/config"
)

// DummyToken is the only credential a client holds in fake workspace mode.
const DummyToken = "fake-workspace-token"

// StateDirName is the directory, under the bundle root's .databricks directory, that holds
// everything the fake workspace mode writes.
const StateDirName = "fake-workspace"

// Session is the fake standing in for one workspace, for the length of this process.
type Session struct {
	Mode     Mode
	Identity Identity

	// Root is the directory the fake keeps its state under: the bundle root, or the working
	// directory outside a bundle.
	Root string

	backend Backend
}

var (
	sessionsMu sync.Mutex
	sessions   = map[string]*Session{}
)

// Open returns the fake standing in for the workspace id, starting it on first use. Every
// client of this process that targets the same workspace from the same root shares it.
func Open(ctx context.Context, id Identity, root string) (*Session, error) {
	mode := GetMode(ctx)
	if !mode.Enabled {
		return nil, errors.New("fake workspace mode is not enabled")
	}
	if err := mode.Validate(); err != nil {
		return nil, err
	}
	if id.Host == "" {
		id.Host = DefaultHost
	}

	s := &Session{Mode: mode, Identity: id, Root: root}

	sessionsMu.Lock()
	defer sessionsMu.Unlock()

	key := s.Dir()
	if existing, ok := sessions[key]; ok {
		return existing, nil
	}

	backend, err := newBackend(ctx, BackendOptions{
		Name:     mode.Name,
		Identity: id,
		Dir:      s.BackendDir(),
	})
	if err != nil {
		return nil, err
	}
	s.backend = backend
	sessions[key] = s
	return s, nil
}

// CloseAll closes every fake this process opened. A command calls it once, when it ends,
// whether it succeeded or not: a failed deploy has still changed the fake.
func CloseAll(ctx context.Context) error {
	sessionsMu.Lock()
	defer sessionsMu.Unlock()

	var errs []error
	for key, s := range sessions {
		errs = append(errs, s.backend.Close(ctx))
		delete(sessions, key)
	}
	return errors.Join(errs...)
}

// Transport answers requests addressed to the workspace.
func (s *Session) Transport() http.RoundTripper {
	return s.backend
}

// Dir holds everything the fake workspace mode keeps for this workspace:
// <root>/.databricks/fake-workspace/<name>/<host>.
func (s *Session) Dir() string {
	return filepath.Join(s.Root, ".databricks", StateDirName, s.Mode.Name, HostKey(s.Identity.Host))
}

// BackendDir is where the backend keeps its state.
func (s *Session) BackendDir() string {
	return filepath.Join(s.Dir(), "world")
}

// BundleStateDir is the bundle's local state directory for a target. In fake workspace mode
// it takes the place of .databricks/bundle/<target>, which belongs to the real workspace.
func (s *Session) BundleStateDir(target string) string {
	return filepath.Join(s.Dir(), "bundle", target)
}

// NewConfig returns the SDK configuration of every client in fake workspace mode: the
// workspace being stood in for, a dummy token and the fake's transport. It reads nothing
// from the environment, .databrickscfg or a token cache.
func (s *Session) NewConfig() *config.Config {
	return &config.Config{
		Host:        s.Identity.Host,
		WorkspaceID: s.Identity.WorkspaceID,
		Token:       DummyToken,
		AuthType:    "pat",

		// An empty list makes the SDK use its default loaders, which read the environment
		// and .databrickscfg.
		Loaders: []config.Loader{noopLoader{}},

		// Without a resolver the SDK fetches /.well-known/databricks-config from the host.
		HostMetadataResolver: func(context.Context, string) (*config.HostMetadata, error) {
			return nil, nil
		},

		HTTPTransport: s.Transport(),
	}
}

type noopLoader struct{}

func (noopLoader) Name() string                   { return "fake-workspace" }
func (noopLoader) Configure(*config.Config) error { return nil }

var hostKeyUnsafe = regexp.MustCompile(`[^a-z0-9.-]+`)

// HostKey turns a workspace URL into a directory name. Two URLs of one workspace host map
// to the same name, so that every command targeting the host finds the same fake.
func HostKey(host string) string {
	h := strings.ToLower(strings.TrimSpace(host))
	if u, err := url.Parse(h); err == nil && u.Host != "" {
		h = u.Host
	}
	h = hostKeyUnsafe.ReplaceAllString(h, "_")
	h = strings.Trim(h, "._-")
	if h == "" {
		return "default"
	}
	return h
}
