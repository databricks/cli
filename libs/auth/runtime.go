package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/databricks-sdk-go/common/environment"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/config/credentials"
	"github.com/databricks/databricks-sdk-go/logger"
)

// runtimeProcDir is where the Databricks Runtime workspace filesystem serves
// the credentials of the notebook command that started the calling process.
// It resolves "self" to that command through the caller's parent processes,
// so it works from %sh and from any subprocess of a notebook cell.
const runtimeProcDir = "/Workspace/.proc/self"

// RuntimeCredentials authenticates as the user running the current notebook
// command on Databricks compute, as the Python SDK's runtime strategy does.
// The CLI runs as a subprocess of the notebook, as in %sh, so this reads the
// credential from the workspace filesystem, as the Git credential helper on
// Databricks compute does. The Go SDK has no such strategy yet, so the CLI's
// chain carries this one.
//
// It applies only when DATABRICKS_RUNTIME_VERSION is set and the workspace
// filesystem returns a token. It never sends that token to another workspace:
// if Host is set to a different workspace, it declines. It also declines
// when any other credential, such as a token or a client secret, is
// configured, so it never replaces the identity the caller chose.
//
// On serverless compute and on clusters in standard access mode, the
// workspace filesystem reports a proxy as the host: a loopback address on
// serverless, a private address over plain http on the cluster network in
// standard mode. Requests then go to the workspace URL that the proxy's
// /.well-known/databricks-config names, so that Host matches the workspace a
// bundle or profile names. The token is never sent to the proxy itself,
// since nothing authenticates it.
//
// A configured SPOG (unified) host also gets the token, with the configured
// workspace ID routing requests to this workspace, when that ID is this
// workspace's, the host reports that it is unified, and it is on a domain
// Databricks controls. The notebook context names the account's custom URL
// host, but a subprocess can't read it, so the domain stands in for it.
type RuntimeCredentials struct {
	// procDir overrides runtimeProcDir in tests.
	procDir string
	// setupTimeout overrides runtimeSetupTimeout in tests.
	setupTimeout time.Duration
	// isTrustedUnifiedHost overrides isDatabricksControlledDomain in tests.
	isTrustedUnifiedHost func(hostname string) bool
}

func (c RuntimeCredentials) Name() string {
	return "runtime"
}

// Configure records why it didn't apply on Databricks compute, for
// [defaultCredentials] to report when no strategy applies: the chain only logs
// a strategy's error at debug level.
func (c RuntimeCredentials) Configure(ctx context.Context, cfg *config.Config) (credentials.CredentialsProvider, error) {
	cp, err := c.configure(ctx, cfg)
	if err != nil {
		recordRuntimeAuthReason(ctx, err.Error())
	}
	return cp, err
}

func (c RuntimeCredentials) configure(ctx context.Context, cfg *config.Config) (credentials.CredentialsProvider, error) {
	if cfg.GroupID != "" {
		return nil, fmt.Errorf("auth type %q does not support group role assumption. Use Databricks OAuth authentication", c.Name())
	}
	if env.Get(ctx, "DATABRICKS_RUNTIME_VERSION") == "" {
		return nil, nil
	}
	if attr := configuredAuthAttribute(cfg); attr != "" {
		// Credentials the caller configured win, even when they fail: falling
		// back to the notebook user would silently change who the program
		// acts as.
		logger.Debugf(ctx, "runtime auth: %q is configured", attr)
		return nil, nil
	}
	dir := c.procDir
	if dir == "" {
		dir = runtimeProcDir
	}
	// Bound the setup: Config holds its auth lock while a strategy is
	// configured, and the refresh client retries a refused connection for
	// minutes.
	timeout := c.setupTimeout
	if timeout == 0 {
		timeout = runtimeSetupTimeout
	}
	setupCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	procHost, err := readRuntimeHost(setupCtx, newRuntimeFile(filepath.Join(dir, "host")))
	if errors.Is(err, fs.ErrNotExist) {
		// No workspace filesystem, or it hides credentials on this compute.
		declineRuntimeAuth(ctx, "%v", err)
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	tokenFile := newRuntimeFile(filepath.Join(dir, "token"))
	if _, err := readRuntimeToken(setupCtx, tokenFile); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			declineRuntimeAuth(ctx, "%v", err)
			return nil, nil
		}
		return nil, err
	}
	host, meta, err := runtimeWorkspaceHost(setupCtx, cfg, procHost)
	if err != nil {
		declineRuntimeAuth(ctx, "%v", err)
		return nil, nil
	}
	if meta != nil && meta.WorkspaceID != "" && cfg.WorkspaceID != "" && cfg.WorkspaceID != meta.WorkspaceID {
		// On a unified host the workspace ID, not the host, selects the
		// workspace a request acts in.
		return nil, fmt.Errorf("workspace ID %q is not the workspace of this Databricks Runtime (%q)", cfg.WorkspaceID, meta.WorkspaceID)
	}
	if meta != nil && meta.HostType != config.WorkspaceHost && meta.HostType != config.HostTypeUnknown && (cfg.WorkspaceID == "" || meta.WorkspaceID == "") {
		// Requests to a unified host route by workspace ID, so it must be
		// configured and match the one the runtime reports. Setting it here
		// would race with clients that read it unlocked.
		declineRuntimeAuth(ctx, "%q is a %s and the workspace ID is not configured or not reported", host, meta.HostType)
		return nil, nil
	}
	switch {
	case cfg.Host == "":
		cfg.Host = host
	case strings.EqualFold(cfg.Host, host):
		// Keep the configured spelling of this workspace's URL.
	default:
		if err := c.checkUnifiedHost(setupCtx, cfg, host, meta); err != nil {
			return nil, err
		}
	}
	return runtimeTokenHeader(tokenFile, timeout), nil
}

// checkUnifiedHost returns nil if cfg.Host, which isn't host, is a unified
// host that cfg.WorkspaceID routes to this Databricks Runtime's workspace.
// meta is the runtime's host metadata, if the host came from its proxy.
func (c RuntimeCredentials) checkUnifiedHost(ctx context.Context, cfg *config.Config, host string, meta *config.HostMetadata) error {
	notThisWorkspace := fmt.Errorf("host %q is not the workspace of this Databricks Runtime (%q)", cfg.Host, host)
	u, err := url.Parse(cfg.Host)
	if err != nil || u.Scheme != "https" || cfg.WorkspaceID == "" {
		return notThisWorkspace
	}
	trusted := c.isTrustedUnifiedHost
	if trusted == nil {
		trusted = isDatabricksControlledDomain
	}
	if !trusted(u.Hostname()) {
		return notThisWorkspace
	}
	// The configured host is on a Databricks domain, so its metadata can be
	// believed; nothing is sent to it before it says that it is unified.
	configured, err := fetchHostMetadata(ctx, cfg.Host)
	if err != nil || configured.HostType != config.UnifiedHost {
		return notThisWorkspace
	}
	if meta == nil || meta.WorkspaceID == "" {
		// The runtime's host is its workspace's own URL: ask it which
		// workspace it is.
		meta, err = fetchHostMetadata(ctx, host)
		if err != nil {
			return fmt.Errorf("%w: %w", notThisWorkspace, err)
		}
	}
	if meta.WorkspaceID == "" || meta.WorkspaceID != cfg.WorkspaceID {
		return fmt.Errorf("workspace ID %q is not the workspace of this Databricks Runtime (%q)", cfg.WorkspaceID, meta.WorkspaceID)
	}
	return nil
}

// runtimeAuthReasonKey is the context key of where [RuntimeCredentials]
// records why it didn't apply.
type runtimeAuthReasonKey struct{}

// withRuntimeAuthReason returns ctx with a place for [RuntimeCredentials] to
// record why it didn't apply, and that place.
func withRuntimeAuthReason(ctx context.Context) (context.Context, *string) {
	reason := new(string)
	return context.WithValue(ctx, runtimeAuthReasonKey{}, reason), reason
}

func recordRuntimeAuthReason(ctx context.Context, reason string) {
	if r, ok := ctx.Value(runtimeAuthReasonKey{}).(*string); ok {
		*r = reason
	}
}

// declineRuntimeAuth logs and records why runtime auth doesn't apply on this
// Databricks compute.
func declineRuntimeAuth(ctx context.Context, format string, args ...any) {
	reason := fmt.Sprintf(format, args...)
	logger.Debugf(ctx, "runtime auth: %s", reason)
	recordRuntimeAuthReason(ctx, reason)
}

// runtimeTokenHeader sets the token on every request: the workspace filesystem
// replaces the token when it is refreshed, and serves the one for the current
// command. A request without a deadline, such as a credentials chain's dry run
// while Config holds its auth lock, waits at most timeout.
func runtimeTokenHeader(tokenFile *runtimeFile, timeout time.Duration) credentials.CredentialsProvider {
	return credentials.CredentialsProviderFn(func(r *http.Request) error {
		ctx := r.Context()
		if _, ok := ctx.Deadline(); !ok {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, timeout)
			defer cancel()
		}
		token, err := readRuntimeToken(ctx, tokenFile)
		if err != nil {
			return err
		}
		r.Header.Set("Authorization", "Bearer "+token)
		return nil
	})
}

const runtimeSetupTimeout = 10 * time.Second

// runtimeFile reads a workspace filesystem file so that the caller's context
// bounds the wait: a read from a stalled FUSE mount can't be interrupted.
// Overlapping callers share one read, so requests neither queue behind each
// other nor pile up goroutines blocked on a stalled mount. A call made after
// a read finishes starts a new one and sees a refreshed token.
type runtimeFile struct {
	path string
	// readFile is os.ReadFile; tests replace it with a read that stalls.
	readFile func(name string) ([]byte, error)
	mu       sync.Mutex
	inflight *runtimeFileRead
}

type runtimeFileRead struct {
	done chan struct{}
	data []byte
	err  error
}

func newRuntimeFile(path string) *runtimeFile {
	return &runtimeFile{path: path, readFile: os.ReadFile}
}

func (f *runtimeFile) read(ctx context.Context) ([]byte, error) {
	f.mu.Lock()
	r := f.inflight
	if r == nil {
		r = &runtimeFileRead{done: make(chan struct{})}
		f.inflight = r
		go func() {
			r.data, r.err = f.readFile(f.path)
			f.mu.Lock()
			f.inflight = nil
			f.mu.Unlock()
			close(r.done)
		}()
	}
	f.mu.Unlock()
	select {
	case <-r.done:
		return r.data, r.err
	case <-ctx.Done():
		return nil, fmt.Errorf("reading %q: %w", f.path, ctx.Err())
	}
}

// configuredAuthAttribute returns the name of a credential attribute set in
// cfg, or "" if there is none. It skips azure_tenant_id: the Azure CLI
// strategy earlier in the chain fills it in from the host even when it then
// fails, and a tenant ID alone is not a credential.
func configuredAuthAttribute(cfg *config.Config) string {
	for _, a := range config.ConfigAttributes {
		if a.Name == "azure_tenant_id" {
			continue
		}
		if a.HasAuthAttribute() && !a.IsZero(cfg) {
			return a.Name
		}
	}
	return ""
}

// runtimeWorkspaceHost returns the workspace URL for procHost. When procHost
// is a runtime proxy, it returns the https workspace URL from the proxy's
// /.well-known/databricks-config together with that metadata, or an error if
// the proxy doesn't name one.
func runtimeWorkspaceHost(ctx context.Context, cfg *config.Config, procHost string) (string, *config.HostMetadata, error) {
	u, err := url.Parse(procHost)
	if err != nil {
		return "", nil, err
	}
	if !isRuntimeProxy(u) {
		return procHost, nil, nil
	}
	meta, err := fetchHostMetadata(ctx, procHost)
	if err != nil {
		return "", nil, err
	}
	oidc, err := url.Parse(meta.OIDCEndpoint)
	if err != nil || oidc.Scheme != "https" || oidc.Hostname() == "" {
		return "", nil, fmt.Errorf("the host metadata of %q names no https workspace URL", procHost)
	}
	// Nothing authenticates the proxy, so only trust it to name a workspace
	// on a Databricks domain.
	if !isDatabricksDomain(oidc.Hostname()) {
		return "", nil, fmt.Errorf("the host metadata of %q names %q, which is not on a Databricks domain", procHost, oidc.Hostname())
	}
	return (&url.URL{Scheme: oidc.Scheme, Host: oidc.Host}).String(), meta, nil
}

// runtimeProxyMetadataLimit caps the host metadata read from the proxy, which
// is a small JSON document.
const runtimeProxyMetadataLimit = 64 << 10

// fetchHostMetadata reads host's /.well-known/databricks-config. Nothing
// authenticates a runtime proxy, so this doesn't use the refresh client: it
// sends no credential, follows no redirects, uses no HTTP proxy, and reads a
// bounded body.
func fetchHostMetadata(ctx context.Context, host string) (*config.HostMetadata, error) {
	discoveryURL := host + "/.well-known/databricks-config"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, discoveryURL, nil)
	if err != nil {
		return nil, err
	}
	client := &http.Client{
		// One request per client: don't keep an idle connection open.
		Transport: &http.Transport{DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetching host metadata from %q: %w", discoveryURL, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetching host metadata from %q: status %d", discoveryURL, resp.StatusCode)
	}
	var meta config.HostMetadata
	if err := json.NewDecoder(io.LimitReader(resp.Body, runtimeProxyMetadataLimit)).Decode(&meta); err != nil {
		return nil, fmt.Errorf("decoding host metadata from %q: %w", discoveryURL, err)
	}
	return &meta, nil
}

// isDatabricksControlledDomain reports whether hostname is on a domain only
// Databricks can name hosts on: the workspaces' DNS zones, or databricks.com,
// where accounts' custom URL hosts live.
func isDatabricksControlledDomain(hostname string) bool {
	hostname = strings.ToLower(hostname)
	return isDatabricksDomain(hostname) || strings.HasSuffix(hostname, ".databricks.com")
}

func isDatabricksDomain(hostname string) bool {
	hostname = strings.ToLower(hostname)
	for _, e := range environment.AllEnvironments() {
		if strings.HasSuffix(hostname, e.DnsZone) {
			return true
		}
	}
	return false
}

// isRuntimeProxy reports whether u is the proxy that the runtime names
// instead of the workspace: a loopback address on serverless, or a plain
// http private address on the cluster network in standard access mode. The
// token never goes to it, as nothing authenticates it and it may be reached
// in cleartext.
func isRuntimeProxy(u *url.URL) bool {
	if isLoopbackHost(u.Hostname()) {
		return true
	}
	ip := net.ParseIP(u.Hostname())
	return u.Scheme == "http" && ip != nil && ip.IsPrivate()
}

func isLoopbackHost(hostname string) bool {
	if hostname == "localhost" {
		return true
	}
	ip := net.ParseIP(hostname)
	return ip != nil && ip.IsLoopback()
}

// readRuntimeHost returns the workspace URL in the form fixHostIfNeeded
// produces (scheme://host), so it compares equal to a configured Host.
func readRuntimeHost(ctx context.Context, f *runtimeFile) (string, error) {
	path := f.path
	b, err := f.read(ctx)
	if err != nil {
		return "", err
	}
	raw := strings.TrimSpace(string(b))
	if raw == "" {
		return "", fmt.Errorf("%q is empty", path)
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return "", fmt.Errorf("%q does not contain a workspace URL", path)
	}
	// The token must not cross the network in cleartext, so a plain http
	// host is only accepted as a runtime proxy, which the token never goes to.
	if u.Scheme != "https" && !isRuntimeProxy(u) {
		return "", fmt.Errorf("%q names %q, which is neither https nor a runtime proxy", path, u.Host)
	}
	return (&url.URL{Scheme: u.Scheme, Host: u.Host}).String(), nil
}

// runtimeTokenFile is the JSON the workspace filesystem serves at
// /Workspace/.proc/self/token.
type runtimeTokenFile struct {
	Status    string `json:"status"`
	ErrorCode string `json:"error_code"`
	Token     string `json:"pat_token"`
}

func readRuntimeToken(ctx context.Context, file *runtimeFile) (string, error) {
	b, err := file.read(ctx)
	if err != nil {
		return "", err
	}
	var f runtimeTokenFile
	if err := json.Unmarshal(b, &f); err != nil {
		return "", fmt.Errorf("%q: %w", file.path, err)
	}
	if f.Status != "success" || f.Token == "" {
		return "", fmt.Errorf("%q: status %q, error code %q", file.path, f.Status, f.ErrorCode)
	}
	return f.Token, nil
}
