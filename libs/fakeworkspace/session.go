package fakeworkspace

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/databricks-sdk-go/config"
)

// DummyToken is the only credential a client holds in fake workspace mode.
const DummyToken = "fake-workspace-token"

// StateDirName is the directory, under the bundle root's .databricks directory, that holds
// everything the fake workspace mode writes.
const StateDirName = "fake-workspace"

// retryTimeoutSeconds bounds how long the SDK retries a request the fake answers with a
// retriable status. The fake answers at once, so waiting minutes would only hide its error.
const retryTimeoutSeconds = 10

// rateLimitPerSecond is high enough to never hold a request back. The SDK otherwise allows 15
// requests a second, which protects a real workspace and only slows a fake down: a deploy of
// 100 resources spends seconds waiting for it.
const rateLimitPerSecond = 1_000_000

// Session is the fake standing in for one workspace, for the length of this process.
type Session struct {
	Mode     Mode
	Identity Identity

	// Root is the directory the fake keeps its state under: the bundle root, or the working
	// directory outside a bundle.
	Root string

	backend Backend
	lock    *dirLock
}

var (
	sessionsMu sync.Mutex
	sessions   = map[string]*Session{}

	// startBackend starts the backend of a session. Tests replace it with SetBackendForTesting.
	startBackend = newBackend
)

// SetBackendForTesting makes Open start sessions with start instead of the backend the mode
// selects. It returns a function that restores the previous behavior.
func SetBackendForTesting(start func(ctx context.Context, opts BackendOptions) (Backend, error)) (restore func()) {
	sessionsMu.Lock()
	defer sessionsMu.Unlock()
	prev := startBackend
	startBackend = start
	return func() {
		sessionsMu.Lock()
		defer sessionsMu.Unlock()
		startBackend = prev
	}
}

// Open returns the fake standing in for the workspace id, starting it on first use. Every
// client of this process that targets the same workspace from the same root shares it.
//
// Starting a session takes the lock on its directory, so that one command at a time uses the
// fake, and prints one line to stderr naming the host the fake stands in for.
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
	host, err := NormalizeHost(id.Host)
	if err != nil {
		return nil, err
	}
	id.Host = host
	// A relative root would move with the working directory, which a script hand-off changes.
	root, err = filepath.Abs(root)
	if err != nil {
		return nil, err
	}

	s := &Session{Mode: mode, Identity: id, Root: root}

	sessionsMu.Lock()
	defer sessionsMu.Unlock()

	key := s.Dir()
	if existing, ok := sessions[key]; ok {
		return existing, nil
	}

	if err := writeGitIgnore(root); err != nil {
		return nil, fmt.Errorf("fake workspace mode: %w", err)
	}
	lock, err := acquireDirLock(ctx, s.Dir())
	if err != nil {
		return nil, err
	}

	backend, err := startBackend(ctx, BackendOptions{
		Name:     mode.Name,
		Identity: id,
		Dir:      s.BackendDir(),
	})
	if err != nil {
		return nil, errors.Join(err, lock.release())
	}
	s.backend = backend
	s.lock = lock
	sessions[key] = s

	// The line must never be lost, also for a caller that runs without the command's IO.
	if cmdio.HasIO(ctx) {
		cmdio.LogString(ctx, Announcement(mode, id.Host))
	} else {
		fmt.Fprintln(os.Stderr, Announcement(mode, id.Host))
	}
	return s, nil
}

// NormalizeHost returns host as scheme and host only, such as https://my-workspace.test. A
// host without a scheme gets https, as in the SDK.
func NormalizeHost(host string) (string, error) {
	h := strings.TrimSpace(host)
	if !strings.Contains(h, "://") {
		h = "https://" + h
	}
	u, err := url.Parse(h)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("fake workspace mode: invalid host %q", host)
	}
	return u.Scheme + "://" + strings.ToLower(u.Host), nil
}

// Announcement is the line a command prints to stderr when it starts using a fake.
func Announcement(mode Mode, host string) string {
	return fmt.Sprintf("Using fake workspace %q in place of %s", mode.Name, host)
}

// CloseAll closes every fake this process opened and releases their locks. A command calls it
// once, when it ends, whether it succeeded or not: a failed deploy has still changed the fake.
// Calling it again does nothing.
func CloseAll(ctx context.Context) error {
	sessionsMu.Lock()
	defer sessionsMu.Unlock()

	var errs []error
	for key, s := range sessions {
		delete(sessions, key)
		if err := s.backend.Close(ctx); err != nil {
			errs = append(errs, fmt.Errorf("saving the fake workspace for %s: %w", s.Identity.Host, err))
		}
		errs = append(errs, s.lock.release())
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

		RetryTimeoutSeconds: retryTimeoutSeconds,
		RateLimitPerSecond:  rateLimitPerSecond,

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

// UnusableHostConfig returns the configuration of a client for a host that NormalizeHost
// rejects, such as one with an unresolved ${var.host}. No fake stands in for such a host.
// Like a real client, it fails when it builds its first request, with the SDK's own message,
// and its transport refuses anything that gets further.
func UnusableHostConfig(host string) (*config.Config, error) {
	cfg := &config.Config{
		Token:               DummyToken,
		AuthType:            "pat",
		RetryTimeoutSeconds: retryTimeoutSeconds,
		Loaders:             []config.Loader{noopLoader{}},
		HostMetadataResolver: func(context.Context, string) (*config.HostMetadata, error) {
			return nil, nil
		},
		HTTPTransport: refusingTransport{},
	}
	// Resolved before the host is set: resolving warns about such a host, and resolving the
	// command's configuration already did, as it does in real mode.
	if err := cfg.EnsureResolved(); err != nil {
		return nil, err
	}
	cfg.Host = host
	return cfg, nil
}

// IsFakeConfig reports whether cfg is a configuration of fake workspace mode: one from
// [Session.NewConfig] or [UnusableHostConfig]. A client on any other configuration would
// authenticate to and reach a real workspace.
func IsFakeConfig(cfg *config.Config) bool {
	if cfg == nil || cfg.Token != DummyToken || len(cfg.Loaders) != 1 {
		return false
	}
	_, ok := cfg.Loaders[0].(noopLoader)
	return ok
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
