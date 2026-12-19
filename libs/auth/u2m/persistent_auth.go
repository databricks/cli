package u2m

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/databricks/cli/libs/auth/storage"
	"github.com/databricks/cli/libs/browser"
	"github.com/databricks/cli/libs/databrickscfg/profile"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/databricks-sdk-go/httpclient"
	"github.com/databricks/databricks-sdk-go/logger"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/authhandler"
)

const (
	// appClientID is the public OAuth client ID assigned to the Databricks CLI.
	appClientID = "databricks-cli"

	// defaultPort is the default port for the OAuth2 callback server. If the
	// port is already in use, the next port is tried (8021, 8022, etc.).
	defaultPort = 8020

	// maxPortFallback is the maximum port to try when using the fallback
	// mechanism.
	maxPortFallback = 8040

	// listenerTimeout is the maximum duration spent trying to acquire a
	// listener (including port selection).
	listenerTimeout = 45 * time.Second

	// tokenRefreshBuffer is the duration before token expiry at which the
	// token is proactively refreshed. This prevents callers from receiving
	// near-expired tokens that may expire before the next request.
	tokenRefreshBuffer = 5 * time.Minute

	// Cache update recovery checks immediately and then waits for 25, 50, 100,
	// and 200 milliseconds. This gives a concurrent store writer time to finish
	// while bounding the delay for persistent storage failures to 375 milliseconds.
	storeUpdateRecoveryAttempts = 5

	storeUpdateRecoveryInitialDelay = 25 * time.Millisecond
	storeUpdateRecoveryDelayFactor  = 2

	// Concurrent refreshes can finish at slightly different times, so their
	// expiration times need not be identical.
	storeUpdateRecoveryExpiryDelta = time.Minute
)

var (
	// Internal errors used for testing.
	errListenerTimeout = errors.New("failed to listen on any port: timeout")
	errNoPortAvailable = errors.New("no port available to listen on")
)

// PersistentAuth is an OAuth manager that handles the U2M OAuth flow. Tokens
// are stored in and looked up from the provided store. Tokens include the
// refresh token. On load, if the access token is expired or close to expiry,
// it is refreshed using the refresh token.
//
// The PersistentAuth is safe for concurrent use. The token store is locked
// during token retrieval, refresh and storage.
type PersistentAuth struct {
	clientID string

	// store stores and looks up tokens.
	store storage.Store

	// client is the HTTP client to use for OAuth2 requests.
	client *http.Client

	// transport is the HTTP transport of the default client and endpoint
	// supplier. Nil means the SDK's default transport.
	transport http.RoundTripper

	// endpointSupplier is the HTTP endpointSupplier to use for OAuth2 requests.
	endpointSupplier OAuthEndpointSupplier

	// oAuthArgument defines the workspace or account to authenticate to and the
	// cache key for the token.
	oAuthArgument OAuthArgument

	// browser is the function to open a URL in the default browser.
	browser func(url string) error

	// ln is the listener for the OAuth2 callback server.
	ln net.Listener

	// ctx is the context to use for underlying operations. This is needed in
	// order to implement the oauth2.TokenSource interface.
	ctx context.Context

	// redirectAddr is the redirect address for OAuth2 callbacks. The value is
	// set to localhost:PORT by startListener which will dynamically assign a
	// random port. If a value is already provided, it will be used instead
	// (e.g. for testing).
	redirectAddr string

	// Optional port to use for the OAuth2 callback server. If set to 0, the
	// default port with fallback is used. This means that setting a port will
	// disable the fallback mechanism.
	port int

	// netListen is an optional function to listen on a TCP address. If not set,
	// it will use net.Listen by default. This is useful for testing.
	netListen func(network, address string) (net.Listener, error)

	// scopes is the list of OAuth scopes to request.
	scopes []string

	// groupID is the optional group to assume during browser authorization.
	groupID string

	// resources is the list of RFC 8707 resource indicators to send on the
	// authorization request. The Databricks /oidc authorize endpoint reads
	// these to scope the login to a specific protected resource (e.g. an AI
	// Gateway MCP connection), so it can drive that resource's own login
	// before issuing the authorization code. Empty means an unrestricted login.
	resources []string

	// disableOfflineAccess controls whether offline_access scope is requested.
	// When true, offline_access will NOT be automatically added to scopes,
	// meaning the token will not include a refresh token.
	disableOfflineAccess bool

	// discoveryMode enables the login.databricks.com discovery flow.
	// When true, Challenge() uses the discovery token source instead of
	// the standard authhandler flow.
	discoveryMode bool

	// discoveryHost overrides the default login.databricks.com host used by
	// the discovery flow. Empty means the production host.
	discoveryHost string

	// discoveryAccountTarget, when true, instructs the discovery flow to set
	// the top-level `target=ACCOUNT` query parameter on the authorize URL so
	// login.databricks.com lands the user on the account selector instead of
	// the workspace selector. Use for account-only logins.
	discoveryAccountTarget bool

	// noRefresh makes Token() return the cached access token only while it is
	// valid, and never refresh it.
	noRefresh bool
}

type PersistentAuthOption func(*PersistentAuth)

// WithTokenStore sets the token store for the PersistentAuth.
func WithTokenStore(s storage.Store) PersistentAuthOption {
	return func(a *PersistentAuth) {
		a.store = s
	}
}

// WithHttpClient sets the HTTP client for the PersistentAuth.
func WithHttpClient(c *http.Client) PersistentAuthOption {
	return func(a *PersistentAuth) {
		a.client = c
	}
}

// WithHTTPTransport sets the HTTP transport that the PersistentAuth's default
// HTTP client and OAuth endpoint supplier send their requests with. It has no
// effect on a client set with [WithHttpClient] or a supplier set with
// [WithOAuthEndpointSupplier].
func WithHTTPTransport(t http.RoundTripper) PersistentAuthOption {
	return func(a *PersistentAuth) {
		a.transport = t
	}
}

// WithOAuthEndpointSupplier sets the OAuth endpoint supplier for the
// PersistentAuth.
func WithOAuthEndpointSupplier(c OAuthEndpointSupplier) PersistentAuthOption {
	return func(a *PersistentAuth) {
		a.endpointSupplier = c
	}
}

// WithOAuthArgument sets the OAuthArgument for the PersistentAuth.
func WithOAuthArgument(arg OAuthArgument) PersistentAuthOption {
	return func(a *PersistentAuth) {
		a.oAuthArgument = arg
	}
}

// WithClientID sets the OAuth client ID for the PersistentAuth.
func WithClientID(clientID string) PersistentAuthOption {
	return func(a *PersistentAuth) {
		a.clientID = clientID
	}
}

// WithBrowser sets the browser function for the PersistentAuth.
func WithBrowser(b func(url string) error) PersistentAuthOption {
	return func(a *PersistentAuth) {
		a.browser = b
	}
}

// WithPort sets the port for the PersistentAuth.
//
//deadcode:allow retained for parity with the deprecated SDK compatibility API
func WithPort(port int) PersistentAuthOption {
	return func(a *PersistentAuth) {
		a.port = port
	}
}

// WithScopes sets the OAuth scopes for the PersistentAuth.
func WithScopes(scopes []string) PersistentAuthOption {
	return func(a *PersistentAuth) {
		a.scopes = scopes
	}
}

// WithGroupID requests group assumption only for new browser authorization,
// without changing token cache keys or validating cached tokens against the group.
// An empty ID clears any previously configured group ID.
// Device code login rejects nonempty IDs.
func WithGroupID(groupID string) PersistentAuthOption {
	return func(a *PersistentAuth) {
		a.groupID = groupID
	}
}

// WithResources sets the RFC 8707 resource indicators for the PersistentAuth.
// Each value is added as a `resource` query parameter on the authorization
// request.
func WithResources(resources []string) PersistentAuthOption {
	return func(a *PersistentAuth) {
		a.resources = resources
	}
}

// WithDisableOfflineAccess controls whether offline_access scope is requested.
func WithDisableOfflineAccess(disable bool) PersistentAuthOption {
	return func(a *PersistentAuth) {
		a.disableOfflineAccess = disable
	}
}

// WithoutRefresh makes Token() return the cached access token only while it
// is valid and fail with [ErrRefreshDisabled] instead of refreshing it. For a
// best-effort caller that may exit before a refresh finishes: the server
// rotates the single-use refresh token, so an abandoned refresh can lose the
// new one and log the user out.
func WithoutRefresh() PersistentAuthOption {
	return func(a *PersistentAuth) {
		a.noRefresh = true
	}
}

// WithDiscoveryLogin enables the login.databricks.com discovery flow.
// When enabled, Challenge() routes through login.databricks.com instead
// of directly to a workspace OIDC endpoint.
//
// This option is only valid with [DiscoveryOAuthArgument], which is a
// bootstrap-only argument type for discovery login. Once the host has been
// discovered, callers should construct the usual host-based OAuthArgument for
// future PersistentAuth instances (see [DiscoveryOAuthArgument]).
func WithDiscoveryLogin() PersistentAuthOption {
	return func(a *PersistentAuth) {
		a.discoveryMode = true
	}
}

// WithDiscoveryHost overrides the default https://login.databricks.com host
// used by the discovery login flow. Intended for testing and development
// against non-production environments; has no effect unless WithDiscoveryLogin
// is also set. If host has no scheme, https:// is prepended. Trailing slashes
// are trimmed.
func WithDiscoveryHost(host string) PersistentAuthOption {
	return func(a *PersistentAuth) {
		if host != "" && !strings.Contains(host, "://") {
			host = "https://" + host
		}
		a.discoveryHost = host
	}
}

// WithDiscoveryAccountTarget sets the top-level `target=ACCOUNT` query
// parameter on the discovery authorize URL so login.databricks.com lands the
// user on the account selector instead of the workspace selector. Use for
// account-only logins where workspace selection would be a wasted step.
//
// Has no effect unless WithDiscoveryLogin is also set.
func WithDiscoveryAccountTarget() PersistentAuthOption {
	return func(a *PersistentAuth) {
		a.discoveryAccountTarget = true
	}
}

// NewPersistentAuth creates a new PersistentAuth with the provided options.
func NewPersistentAuth(ctx context.Context, opts ...PersistentAuthOption) (*PersistentAuth, error) {
	p := &PersistentAuth{
		clientID: appClientID, // defaults to databricks-cli
	}
	for _, opt := range opts {
		opt(p)
	}
	// By default, PersistentAuth uses the default ApiClient to make HTTP
	// requests. Furthermore, if the endpointSupplier is not provided, it uses
	// this same client to fetch the OAuth endpoints. If the HTTP client is
	// provided but the endpointSupplier is not, we construct a default
	// ApiClient for use with BasicOAuthClient.
	apiClient := httpclient.NewApiClient(httpclient.ClientConfig{Transport: p.transport})
	if p.client == nil {
		p.client = &http.Client{
			Transport: apiClient,
			// 30 seconds matches the default timeout of the ApiClient
			Timeout: 30 * time.Second,
		}
	}
	if p.endpointSupplier == nil {
		p.endpointSupplier = &BasicOAuthEndpointSupplier{
			Client: apiClient,
		}
	}
	if p.store == nil {
		p.store = storage.NewMemoryStore()
	}
	if err := p.validateArg(); err != nil {
		return nil, err
	}
	if p.browser == nil {
		p.browser = func(url string) error { return browser.Open(ctx, url) }
	}
	p.ctx = ctx
	return p, nil
}

// loadToken loads the cached OAuth2 token for the configured OAuthArgument
// using GetCacheKey(). The returned token may be expired; callers are
// responsible for deciding whether and how to refresh it.
func (a *PersistentAuth) loadToken() (*oauth2.Token, error) {
	e, err := a.store.Lookup(a.oAuthArgument.GetCacheKey())
	if err != nil {
		return nil, fmt.Errorf("cache: %w", err)
	}
	return a.tokenOf(e)
}

// tokenOf returns the token of a cache entry read under this PersistentAuth's
// key, or an error when the entry has none or holds a token for another host.
// Every read of the store goes through it, so a token issued for another host
// is never returned, also not by a recovery read after a failed cache update.
func (a *PersistentAuth) tokenOf(e storage.Entry) (*oauth2.Token, error) {
	// An entry that holds a pending login has no token yet.
	if e.Token == nil {
		return nil, fmt.Errorf("cache: %w", storage.ErrNotFound)
	}
	// The key is the profile name and carries no host, so the entry records the
	// host the token was issued for. An entry written by a CLI version that
	// recorded no host is accepted only when the access token itself names the
	// host as its issuer; the next refresh then records it.
	// An entry under the host key itself needs no check: its key is the host.
	want := a.hostKey()
	if want == "" || want == a.oAuthArgument.GetCacheKey() {
		return e.Token, nil
	}
	issued := e.Host
	if issued == "" {
		issued = tokenIssuer(e.Token.AccessToken)
	}
	if !sameIssuer(issued, want) {
		return nil, &TokenHostMismatchError{Key: a.oAuthArgument.GetCacheKey(), StoredHost: e.Host, Issuer: issued, Host: want}
	}
	return e.Token, nil
}

// tokenIssuer returns the "iss" claim of a JWT access token, or "" for a token
// that is not a JWT or has no issuer. Databricks OAuth tokens name the host
// that issued them: "<host>/oidc" for a workspace and
// "<host>/oidc/accounts/<id>" for an account. The signature is not checked:
// the claim only decides whether a token the user already holds may be sent to
// this host, so a forged claim gains nothing the user could not do anyway.
func tokenIssuer(accessToken string) string {
	parts := strings.Split(accessToken, ".")
	if len(parts) != 3 {
		return ""
	}
	payload, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return ""
	}
	var claims struct {
		Issuer string `json:"iss"`
	}
	if json.Unmarshal(payload, &claims) != nil {
		return ""
	}
	return claims.Issuer
}

// hostKey is the host key the token is issued for, recorded in every entry
// this PersistentAuth writes and compared on every load.
func (a *PersistentAuth) hostKey() string {
	return storage.HostKey(a.oAuthArgument)
}

// issuedFor is the identity a host key ("<host>/oidc/accounts/<id>"), an
// issuer ("<host>/oidc" or "<host>/oidc/accounts/<id>") or a host names: the
// canonical host (profile.CanonicalHost: scheme and host, without the default
// port, lowercased since hostnames are case-insensitive) and the account ID,
// "" when the value has none.
type issuedFor struct {
	host      string
	accountID string
}

// accountPathPrefix precedes the account ID in an account host key and in the
// issuer of an account token.
const accountPathPrefix = "/oidc/accounts/"

func parseIssuedFor(hostKey string) issuedFor {
	u, err := url.Parse(hostKey)
	if err != nil || u.Hostname() == "" {
		return issuedFor{host: hostKey}
	}
	id := issuedFor{host: strings.ToLower(profile.CanonicalHost(u.Scheme + "://" + u.Host))}
	if rest, ok := strings.CutPrefix(u.Path, accountPathPrefix); ok {
		id.accountID, _, _ = strings.Cut(rest, "/")
	}
	return id
}

// sameIssuer reports whether two host keys, issuers or hosts name the same
// host and, when both name an account, the same account. A discovery login
// records the bare host of an account, and a workspace token's issuer names
// no account, so a missing account ID on one side matches any on the other.
func sameIssuer(a, b string) bool {
	x, y := parseIssuedFor(a), parseIssuedFor(b)
	if x.host != y.host {
		return false
	}
	return x.accountID == "" || y.accountID == "" || x.accountID == y.accountID
}

// Token loads the OAuth2 token for the given OAuthArgument from the cache. If
// the token is expired or close to expiry, it is refreshed using the refresh
// token. When a proactive refresh (token still valid but near expiry) fails,
// the existing token is returned so the caller is not blocked.
func (a *PersistentAuth) Token() (*oauth2.Token, error) {
	t, err := a.loadToken()
	if err != nil {
		return nil, err
	}
	if a.noRefresh {
		if !t.Valid() {
			return nil, ErrRefreshDisabled
		}
	} else if needsRefresh(t) {
		if refreshedToken, err := a.refresh(t); err == nil {
			t = refreshedToken
		} else if !t.Valid() {
			return nil, fmt.Errorf("token refresh: %w", err)
		} else {
			logger.Debugf(a.ctx, "proactive token refresh failed, returning existing token: %v", err)
		}
	}
	t.RefreshToken = ""
	return t, nil
}

// ForceRefreshToken loads the OAuth2 token from the cache by GetCacheKey(),
// refreshes it unconditionally, and stores the refreshed token back under the
// same key. Unlike Token(), if the refresh fails the error is always returned
// -- the caller explicitly asked for a fresh token, so silently falling back
// to a stale one would be incorrect.
func (a *PersistentAuth) ForceRefreshToken() (*oauth2.Token, error) {
	t, err := a.loadToken()
	if err != nil {
		return nil, err
	}
	t, err = a.refresh(t)
	if err != nil {
		return nil, fmt.Errorf("forced token refresh: %w", err)
	}
	t.RefreshToken = ""
	return t, nil
}

// needsRefresh returns true when the token should be refreshed, either because
// it is no longer valid or because it will expire within the
// tokenRefreshBuffer window.
func needsRefresh(t *oauth2.Token) bool {
	if !t.Valid() {
		return true
	}
	return !t.Expiry.IsZero() && time.Until(t.Expiry) < tokenRefreshBuffer
}

// isFreshReplacement reports whether cached changed from old, is valid, and
// does not expire significantly sooner than candidate.
func isFreshReplacement(old, candidate, cached *oauth2.Token) bool {
	if cached.AccessToken == old.AccessToken || !cached.Valid() {
		return false
	}
	if cached.Expiry.IsZero() {
		return true
	}
	if candidate.Expiry.IsZero() {
		return false
	}
	return !cached.Expiry.Before(candidate.Expiry.Add(-storeUpdateRecoveryExpiryDelta))
}

// recoverStoreUpdate checks whether a concurrent store update completed.
// Retrying reads instead of writes avoids recreating the write race.
func (a *PersistentAuth) recoverStoreUpdate(old, candidate *oauth2.Token) *oauth2.Token {
	delay := storeUpdateRecoveryInitialDelay
	for attempt := range storeUpdateRecoveryAttempts {
		if attempt > 0 {
			timer := time.NewTimer(delay)
			select {
			case <-a.ctx.Done():
				timer.Stop()
				return nil
			case <-timer.C:
			}
			delay *= storeUpdateRecoveryDelayFactor
		}

		cached, err := a.store.Lookup(a.oAuthArgument.GetCacheKey())
		if err != nil {
			continue
		}
		// A concurrent login for another host under the same key is not a
		// replacement, however fresh its token is.
		t, err := a.tokenOf(cached)
		if err == nil && isFreshReplacement(old, candidate, t) {
			return t
		}
	}
	return nil
}

// refresh refreshes the token for the given OAuthArgument, storing the new
// token in the cache.
//
// This read-refresh-write sequence is not coordinated across processes.
// Because the CLI is stateless, two separate CLI invocations can load the same
// cached refresh token, both attempt a refresh, and race to update the cache.
// This should be fixed in a follow-up by adding cross-process coordination
// around refresh and cache writes.
func (a *PersistentAuth) refresh(oldToken *oauth2.Token) (*oauth2.Token, error) {
	// Fail fast with ErrMissingRefreshToken instead of letting the oauth2
	// library attempt to refresh and return a misleading error (e.g. "token
	// expired" when the real problem is that the cached token is not
	// refresh-capable).
	if oldToken.RefreshToken == "" {
		return nil, ErrMissingRefreshToken
	}
	cfg, err := a.oauth2Config(a.ctx)
	if err != nil {
		return nil, err
	}
	ctx := a.setOAuthContext(a.ctx)
	// Force the oauth2 library to refresh by ensuring the token appears
	// expired. PersistentAuth owns the refresh decision (including the
	// proactive buffer), so the oauth2 library should always perform the
	// refresh when asked.
	expired := *oldToken
	expired.Expiry = time.Now().Add(-time.Minute)
	t, err := cfg.TokenSource(ctx, &expired).Token()
	if err != nil {
		// Invalid refresh tokens get their own error type so they can be
		// better presented to users.
		if _, _, description := oauthErrorResponse(err); description == "Refresh token is invalid" {
			return nil, &InvalidRefreshTokenError{err}
		}
		return nil, oauthError(err)
	}
	err = a.store.Put(a.oAuthArgument.GetCacheKey(), storage.Entry{Token: t, Host: a.hostKey()})
	if errors.Is(err, storage.ErrAccessTokenNotStored) {
		// The new refresh token is stored, which is what the next command
		// needs. Without the access token, it refreshes again.
		log.Debugf(a.ctx, "token refresh: %v", err)
		return t, nil
	}
	if err != nil {
		if cached := a.recoverStoreUpdate(oldToken, t); cached != nil {
			return cached, nil
		}
		return nil, fmt.Errorf("cache update: %w", err)
	}
	return t, nil
}

// Challenge initiates the OAuth2 login flow for the given OAuthArgument. The
// OAuth2 flow is started by opening the browser to the OAuth2 authorization
// URL. The user is redirected to the callback server on appRedirectAddr. The
// callback server listens for the redirect from the identity provider and
// exchanges the authorization code for an access token. The caller is
// responsible for storing the returned token.
func (a *PersistentAuth) Challenge() (*oauth2.Token, error) {
	if a.discoveryMode {
		return a.discoveryChallenge()
	}
	err := a.startListener(a.ctx)
	if err != nil {
		return nil, fmt.Errorf("starting listener: %w", err)
	}
	// The listener will be closed by the callback server automatically, but if
	// the callback server is not created, we need to close the listener manually.
	defer a.Close()

	cfg, err := a.oauth2Config(a.ctx)
	if err != nil {
		return nil, fmt.Errorf("fetching oauth config: %w", err)
	}
	cb, err := a.newCallbackServer()
	if err != nil {
		return nil, fmt.Errorf("callback server: %w", err)
	}
	defer cb.Close()

	state, pkce, err := a.stateAndPKCE()
	if err != nil {
		return nil, fmt.Errorf("state and pkce: %w", err)
	}
	// make OAuth2 library use our client
	ctx := a.setOAuthContext(a.ctx)
	ts := authhandler.TokenSourceWithPKCE(ctx, cfg, state, cb.Handler, pkce)
	t, err := ts.Token()
	if err != nil {
		return nil, fmt.Errorf("authorize: %w", err)
	}
	return t, nil
}

// discoveryChallenge handles the login.databricks.com discovery flow.
// The listener must be started before the discovery token source is invoked
// because the challenge needs the redirect address to build the authorize URL.
func (a *PersistentAuth) discoveryChallenge() (*oauth2.Token, error) {
	err := a.startListener(a.ctx)
	if err != nil {
		return nil, fmt.Errorf("starting listener: %w", err)
	}
	defer a.Close()
	ds := &discoveryTokenSource{pa: a, host: a.discoveryHost}
	if a.discoveryAccountTarget {
		ds.target = discoveryTargetAccount
	}
	return ds.challenge()
}

// startListener starts a listener on appRedirectAddr, retrying if the address
// is already in use.
func (a *PersistentAuth) startListener(ctx context.Context) error {
	if a.port != 0 { // if port is set, use it
		return a.startListenerWithPort(a.port)
	}
	return a.startListenerWithFallback(ctx)
}

// startListenerWithFallback starts a listener that will try to find a free
// port to listen on starting from the default port and incrementing by 1 until
// a free port is found.
func (a *PersistentAuth) startListenerWithFallback(ctx context.Context) error {
	startTime := time.Now()
	for port := defaultPort; port <= maxPortFallback; port++ {
		if time.Since(startTime) > listenerTimeout {
			return errListenerTimeout
		}
		if err := a.startListenerWithPort(port); err != nil {
			logger.Debugf(ctx, "failed to listen on %d: %v, retrying", port, err)
			continue
		}
		logger.Debugf(ctx, "OAuth callback server listening on %s", a.redirectAddr)
		return nil
	}
	return errNoPortAvailable
}

func (a *PersistentAuth) startListenerWithPort(port int) error {
	addr := fmt.Sprintf("localhost:%d", port)
	listener, err := a.listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("failed to listen on %s: %w", addr, err)
	}
	a.ln = listener
	a.redirectAddr = addr
	return nil
}

func (a *PersistentAuth) listen(network, addr string) (net.Listener, error) {
	if a.netListen != nil {
		return a.netListen(network, addr)
	}
	return net.Listen(network, addr)
}

func (a *PersistentAuth) Close() error {
	if a.ln == nil {
		return nil
	}
	return a.ln.Close()
}

// validateArg ensures that the OAuthArgument is either a WorkspaceOAuthArgument,
// AccountOAuthArgument, UnifiedOAuthArgument, or a bootstrap-only
// DiscoveryOAuthArgument paired with WithDiscoveryLogin.
func (a *PersistentAuth) validateArg() error {
	if a.oAuthArgument == nil {
		return errors.New("missing OAuthArgument")
	}
	_, isWorkspaceArg := a.oAuthArgument.(WorkspaceOAuthArgument)
	_, isAccountArg := a.oAuthArgument.(AccountOAuthArgument)
	_, isUnifiedArg := a.oAuthArgument.(UnifiedOAuthArgument)
	_, isDiscoveryArg := a.oAuthArgument.(DiscoveryOAuthArgument)
	if !isWorkspaceArg && !isAccountArg && !isUnifiedArg && !isDiscoveryArg {
		return fmt.Errorf("unsupported OAuthArgument type: %T, must implement WorkspaceOAuthArgument, AccountOAuthArgument, UnifiedOAuthArgument, or DiscoveryOAuthArgument", a.oAuthArgument)
	}
	if isDiscoveryArg && !a.discoveryMode {
		return fmt.Errorf("discovery OAuthArgument %T requires WithDiscoveryLogin; after discovery, construct a WorkspaceOAuthArgument for the discovered host, or a UnifiedOAuthArgument for the per-account URL when the login returned a target workspace", a.oAuthArgument)
	}
	if a.discoveryMode && !isDiscoveryArg {
		return fmt.Errorf("discovery login requires DiscoveryOAuthArgument, got %T", a.oAuthArgument)
	}
	return nil
}

// resolveScopes returns the effective OAuth scopes for this PersistentAuth.
// It defaults to "all-apis" for backwards compatibility, and prepends
// "offline_access" unless disabled.
func (a *PersistentAuth) resolveScopes() []string {
	scopes := a.scopes
	if len(scopes) == 0 {
		scopes = []string{"all-apis"}
	}
	if !a.disableOfflineAccess {
		scopes = append([]string{"offline_access"}, scopes...)
	}
	return scopes
}

// oauth2Config returns the OAuth2 configuration for the given OAuthArgument.
func (a *PersistentAuth) oauth2Config(ctx context.Context) (*oauth2.Config, error) {
	scopes := a.resolveScopes()

	var endpoints *OAuthAuthorizationServer
	var err error
	switch argg := a.oAuthArgument.(type) {
	case WorkspaceOAuthArgument:
		endpoints, err = a.endpointSupplier.GetWorkspaceOAuthEndpoints(ctx, argg.GetWorkspaceHost())
	case AccountOAuthArgument:
		endpoints, err = a.endpointSupplier.GetAccountOAuthEndpoints(
			ctx, argg.GetAccountHost(), argg.GetAccountId(),
		)
	case UnifiedOAuthArgument:
		endpoints, err = a.endpointSupplier.GetUnifiedOAuthEndpoints(ctx, argg.GetHost(), argg.GetAccountId())
	case DiscoveryOAuthArgument:
		return nil, fmt.Errorf("discovery OAuthArgument %T is only supported with WithDiscoveryLogin during Challenge; after discovery, construct a WorkspaceOAuthArgument for the discovered host, or a UnifiedOAuthArgument for the per-account URL when the login returned a target workspace", a.oAuthArgument)
	default:
		return nil, fmt.Errorf("unsupported OAuthArgument type: %T, must implement either WorkspaceOAuthArgument, AccountOAuthArgument or UnifiedOAuthArgument interface", a.oAuthArgument)
	}
	if err != nil {
		return nil, fmt.Errorf("fetching OAuth endpoints: %w", err)
	}
	authURL, err := a.appendAuthorizationParams(endpoints.AuthorizationEndpoint)
	if err != nil {
		return nil, err
	}
	return &oauth2.Config{
		ClientID: a.clientID,
		Endpoint: oauth2.Endpoint{
			AuthURL:       authURL,
			TokenURL:      endpoints.TokenEndpoint,
			DeviceAuthURL: endpoints.DeviceAuthorizationEndpoint,
			AuthStyle:     oauth2.AuthStyleInParams,
		},
		RedirectURL: "http://" + a.redirectAddr,
		Scopes:      scopes,
	}, nil
}

// appendAuthorizationParams adds group assumption and RFC 8707 `resource`
// indicators to an authorization endpoint URL, preserving unrelated query
// parameters. A supplied group replaces any existing assume_group values.
// The oauth2 library appends its own parameters (client_id, PKCE, etc.) after
// these when it builds the final authorization URL.
func (a *PersistentAuth) appendAuthorizationParams(authURL string) (string, error) {
	if a.groupID == "" && len(a.resources) == 0 {
		return authURL, nil
	}
	u, err := url.Parse(authURL)
	if err != nil {
		return "", fmt.Errorf("parsing authorization endpoint: %w", err)
	}
	q := u.Query()
	if a.groupID != "" {
		q.Set("assume_group", a.groupID)
	}
	for _, r := range a.resources {
		q.Add("resource", r)
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func (a *PersistentAuth) stateAndPKCE() (string, *authhandler.PKCEParams, error) {
	verifier, err := a.randomString(64)
	if err != nil {
		return "", nil, fmt.Errorf("verifier: %w", err)
	}
	verifierSha256 := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(verifierSha256[:])
	state, err := a.randomString(16)
	if err != nil {
		return "", nil, fmt.Errorf("state: %w", err)
	}
	return state, &authhandler.PKCEParams{
		Challenge:       challenge,
		ChallengeMethod: "S256",
		Verifier:        verifier,
	}, nil
}

func (a *PersistentAuth) randomString(size int) (string, error) {
	raw := make([]byte, size)
	// ignore error as rand.Reader never returns an error
	_, err := rand.Read(raw)
	if err != nil {
		return "", fmt.Errorf("rand.Read: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func (a *PersistentAuth) setOAuthContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, oauth2.HTTPClient, a.client)
}

var _ oauth2.TokenSource = (*PersistentAuth)(nil)
