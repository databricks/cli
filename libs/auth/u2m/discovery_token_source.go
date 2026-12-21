package u2m

import (
	"errors"
	"fmt"
	"net/url"
	"strings"

	"golang.org/x/oauth2"
)

// defaultLoginDatabricksHost is the production host used for discovery login
// when no override is configured via WithDiscoveryHost.
const defaultLoginDatabricksHost = "https://login.databricks.com"

// DeriveHostFromIssuer extracts the host (scheme + host) from an issuer URL
// returned in the OAuth callback iss parameter.
//
// Examples:
//
//	"https://adb-xxx.azuredatabricks.net/oidc"           -> "https://adb-xxx.azuredatabricks.net"
//	"https://accounts.cloud.databricks.com/oidc"         -> "https://accounts.cloud.databricks.com"
//	"https://nike.databricks.com/oidc/accounts/xxx"      -> "https://nike.databricks.com"
func DeriveHostFromIssuer(issuer string) (string, error) {
	if issuer == "" {
		return "", errors.New("issuer must not be empty")
	}
	u, err := url.Parse(issuer)
	if err != nil {
		return "", fmt.Errorf("parsing issuer URL %q: %w", issuer, err)
	}
	// Allow http for localhost (consistent with validateHost in workspace_oauth_argument.go).
	local := u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "::1")
	if u.Scheme != "https" && !local {
		return "", fmt.Errorf("issuer must use https scheme: %q", issuer)
	}
	if u.Host == "" {
		return "", fmt.Errorf("issuer must have a non-empty host: %q", issuer)
	}
	return fmt.Sprintf("%s://%s", u.Scheme, u.Host), nil
}

// DeriveTokenEndpoint derives the token endpoint from an issuer URL by
// appending /v1/token to the issuer path.
//
// Example:
//
//	"https://adb-xxx.net/oidc" -> "https://adb-xxx.net/oidc/v1/token"
func DeriveTokenEndpoint(issuer string) string {
	return strings.TrimRight(issuer, "/") + "/v1/token"
}

// discoveryTargetAccount is the value of the `target` query parameter that
// tells login.databricks.com to land the user on the account selector instead
// of the workspace selector. Used when the caller has signaled (e.g. via
// WithDiscoveryAccountTarget) that they only want account-level access.
const discoveryTargetAccount = "ACCOUNT"

// BuildDiscoveryAuthorizeURL builds the login.databricks.com URL that initiates
// the discovery OAuth flow. The OIDC authorize path with all OAuth query params
// is URL-encoded as the destination_url parameter.
func BuildDiscoveryAuthorizeURL(redirectAddr, state string, pkce PKCEParams, scopes []string) string {
	d := &discoveryTokenSource{pa: &PersistentAuth{redirectAddr: redirectAddr, clientID: appClientID}}
	return d.buildDiscoveryAuthorizeURL(state, pkce, scopes, false)
}

// buildDiscoveryAuthorizeURL builds the discovery URL on d.host, using
// defaultLoginDatabricksHost if d.host is empty and trimming trailing slashes
// to avoid a double slash before the query. Discovery reads a nonempty d.target
// as the top-level target parameter to select a page (e.g. "ACCOUNT" for the
// account selector), while the nested OIDC authorization request in
// destination_url carries assume_group when d.pa.groupID is set.
func (d *discoveryTokenSource) buildDiscoveryAuthorizeURL(state string, pkce PKCEParams, scopes []string, acceptAccountToken bool) string {
	// Build the nested OIDC authorize path with query parameters.
	authParams := url.Values{}
	authParams.Set("client_id", d.pa.clientID)
	authParams.Set("redirect_uri", "http://"+d.pa.redirectAddr)
	authParams.Set("response_type", "code")
	authParams.Set("scope", strings.Join(scopes, " "))
	authParams.Set("state", state)
	authParams.Set("code_challenge", pkce.Challenge)
	authParams.Set("code_challenge_method", pkce.ChallengeMethod)
	if d.pa.groupID != "" {
		authParams.Set("assume_group", d.pa.groupID)
	}
	if acceptAccountToken {
		// Lets a SPOG host return an account-level code with the workspace the
		// user picked (target_workspace_id), since SPOG profiles use
		// account-level tokens. Only challenge asks for one: it reads
		// target_workspace_id from the callback to save a SPOG profile, while
		// BuildDiscoveryAuthorizeURL's callers would treat the token as a
		// workspace token.
		authParams.Set("accept_account_token", "true")
	}
	destinationURL := "/oidc/v1/authorize?" + authParams.Encode()

	// Wrap the authorize path as the destination_url query parameter on the
	// discovery host.
	topParams := url.Values{}
	if d.target != "" {
		topParams.Set("target", d.target)
	}
	topParams.Set("destination_url", destinationURL)
	host := d.host
	if host == "" {
		host = defaultLoginDatabricksHost
	}
	return strings.TrimRight(host, "/") + "/?" + topParams.Encode()
}

// PKCEParams holds the PKCE challenge parameters used to build the discovery
// authorize URL. This mirrors authhandler.PKCEParams but is used directly so
// the caller does not need to import authhandler.
type PKCEParams struct {
	Challenge       string
	ChallengeMethod string
	Verifier        string
}

// discoveryTokenSource handles the OAuth PKCE flow for login.databricks.com
// discovery login. Unlike the standard flow, the token endpoint is not known
// until the callback provides the iss parameter identifying the workspace.
type discoveryTokenSource struct {
	pa *PersistentAuth
	// host overrides defaultLoginDatabricksHost when non-empty.
	host string
	// target is the value of the top-level `target` query parameter on the
	// authorize URL. When non-empty (e.g. "ACCOUNT"), login.databricks.com
	// routes the user directly to the corresponding selector.
	target string
}

// challenge initiates the discovery OAuth flow through login.databricks.com.
// It builds a custom authorize URL, opens the browser, waits for the callback,
// derives the workspace host and token endpoint from the iss parameter, and
// exchanges the authorization code for tokens. The caller is responsible for
// storing the returned token.
func (d *discoveryTokenSource) challenge() (*oauth2.Token, error) {
	cb, err := d.pa.newCallbackServer()
	if err != nil {
		return nil, fmt.Errorf("callback server: %w", err)
	}
	defer cb.Close()

	state, authPKCE, err := d.pa.stateAndPKCE()
	if err != nil {
		return nil, fmt.Errorf("state and pkce: %w", err)
	}

	scopes := d.pa.resolveScopes()

	pkce := PKCEParams{
		Challenge:       authPKCE.Challenge,
		ChallengeMethod: authPKCE.ChallengeMethod,
		Verifier:        authPKCE.Verifier,
	}
	authorizeURL := d.buildDiscoveryAuthorizeURL(state, pkce, scopes, true)

	res, err := cb.awaitResult(authorizeURL)
	if err != nil {
		return nil, fmt.Errorf("authorize: %w", err)
	}
	code, returnedState, issuer := res.Code, res.State, res.Issuer

	// Validate state matches what we generated before consuming callback data.
	if returnedState != state {
		return nil, fmt.Errorf("state mismatch: expected %q, got %q", state, returnedState)
	}

	if issuer == "" {
		return nil, errors.New("discovery login failed: callback did not include an issuer (iss) parameter")
	}

	// Derive host and token endpoint from the issuer.
	discoveredHost, err := DeriveHostFromIssuer(issuer)
	if err != nil {
		return nil, fmt.Errorf("deriving host from issuer: %w", err)
	}
	tokenEndpoint := DeriveTokenEndpoint(issuer)

	// Exchange authorization code for tokens.
	cfg := &oauth2.Config{
		ClientID: d.pa.clientID,
		Endpoint: oauth2.Endpoint{
			TokenURL:  tokenEndpoint,
			AuthStyle: oauth2.AuthStyleInParams,
		},
		RedirectURL: "http://" + d.pa.redirectAddr,
	}
	ctx := d.pa.setOAuthContext(d.pa.ctx)
	token, err := cfg.Exchange(ctx, code,
		oauth2.SetAuthURLParam("code_verifier", pkce.Verifier))
	if err != nil {
		return nil, fmt.Errorf("token exchange: %w", err)
	}

	discoveryArg, ok := d.pa.oAuthArgument.(DiscoveryOAuthArgument)
	if !ok {
		return nil, fmt.Errorf("discovery login requires DiscoveryOAuthArgument, got %T", d.pa.oAuthArgument)
	}
	discoveryArg.SetDiscoveredHost(discoveredHost)
	discoveryArg.SetTargetWorkspace(res.TargetWorkspaceID, res.PerAccountURL)
	return token, nil
}
