// Package zerobus implements `databricks zerobus ingest`: records are sent in batches
// with the Zerobus SDK unary client, with a table-scoped OAuth token.
package zerobus

import (
	"cmp"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/cli/libs/auth/storage"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/databricks-sdk-go/useragent"
	"golang.org/x/oauth2"
)

// Credentials identify the service principal used to mint Zerobus tokens.
type Credentials struct {
	ClientID     string
	ClientSecret string
}

// TokenSource mints table-scoped Zerobus tokens with the OAuth client-credentials
// grant. With a Store, tokens are cached per workspace, service principal and table.
//
// Zerobus only accepts tokens that carry the Zerobus audience and UC
// authorization_details for the target table. Those can only be requested when
// a token is first issued, so a normal user login token cannot be used.
type TokenSource struct {
	// Host is the workspace URL, for example https://<workspace-url>.
	Host string
	// WorkspaceID routes the token request to the workspace.
	WorkspaceID string
	// Table is the full table name, catalog.schema.table.
	Table string
	// Creds are the service principal's client ID and secret.
	Creds Credentials
	// Source says where Creds came from, for error messages.
	Source string
	// HTTPClient is required. It sends the token request without the workspace
	// authentication, so the request carries only the Basic auth header.
	HTTPClient *http.Client
	// Store optionally caches tokens across commands.
	Store storage.Store
	// CacheError reports store failures, which do not stop the token request.
	CacheError func(context.Context, error)

	token         string
	invalidated   bool
	pendingDelete bool
	// storeTimedOut is set after a store timeout. Each later store call would wait
	// for the keyring again, so the run goes on without the store.
	storeTimedOut bool
}

// Cached tokens need enough lifetime to avoid expiring during a command.
const minTokenLifetime = 5 * time.Minute

// useStore reports whether the run can still call the store.
func (s *TokenSource) useStore() bool {
	return s.Store != nil && !s.storeTimedOut
}

// The key has no secret and no endpoint: after a secret rotation, a cached
// token is still used until it expires. Bump the version if the request changes.
func (s *TokenSource) cacheKey() string {
	return "zerobus|v1|" + strings.TrimRight(s.Host, "/") + "|" + s.WorkspaceID + "|" + s.Creds.ClientID + "|" + s.Table
}

// Token returns the current or cached token, or mints a new one.
func (s *TokenSource) Token(ctx context.Context) (string, error) {
	s.deleteRejected(ctx)
	if s.token != "" {
		return s.token, nil
	}
	if s.useStore() && !s.invalidated {
		e, err := s.Store.Lookup(s.cacheKey())
		if err != nil && !errors.Is(err, storage.ErrNotFound) {
			s.reportCacheError(ctx, "lookup", err)
		}
		if err == nil && e.Token != nil {
			if e.Token.AccessToken != "" && time.Until(e.Token.Expiry) > minTokenLifetime {
				s.token = e.Token.AccessToken
				return s.token, nil
			}
			if !e.Token.Expiry.IsZero() && time.Until(e.Token.Expiry) <= 0 {
				s.pendingDelete = true
				s.deleteRejected(ctx)
			}
		}
	}
	return s.refresh(ctx)
}

func (s *TokenSource) reportCacheError(ctx context.Context, operation string, err error) {
	log.Debugf(ctx, "zerobus token cache: %s: %v", operation, err)
	if _, ok := errors.AsType[*storage.TimeoutError](err); ok {
		s.storeTimedOut = true
	}
	if s.CacheError != nil {
		s.CacheError(ctx, err)
	}
}

// deleteRejected deletes the cache entry that Invalidate marked or that Token
// found expired. Token calls it before a lookup and IngestUnary at the end,
// because the SDK may stop on a rejection before it asks for another token.
func (s *TokenSource) deleteRejected(ctx context.Context) {
	if !s.useStore() || !s.pendingDelete {
		return
	}
	if err := s.Store.Delete(s.cacheKey()); err != nil {
		s.reportCacheError(ctx, "delete", err)
		return
	}
	s.pendingDelete = false
}

// refresh mints a token and keeps it in memory and, when usable, in the cache.
func (s *TokenSource) refresh(ctx context.Context) (string, error) {
	details, err := authorizationDetails(s.Table)
	if err != nil {
		return "", err
	}
	form := url.Values{
		"grant_type":            {"client_credentials"},
		"scope":                 {"all-apis"},
		"resource":              {fmt.Sprintf("api://databricks/workspaces/%s/zerobusDirectWriteApi", s.WorkspaceID)},
		"authorization_details": {details},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(s.Host, "/")+"/oidc/v1/token", strings.NewReader(form.Encode()))
	if err != nil {
		return "", s.tokenError(0, err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", useragent.FromContext(ctx))
	// On a unified host the token endpoint is account-scoped unless the request
	// is routed to a workspace, and an account-scoped mint rejects the UC
	// authorization_details.
	req.Header.Set(auth.WorkspaceIDHeader, s.WorkspaceID)
	// Form-encode credentials before Basic auth so special characters are sent correctly.
	// https://github.com/golang/oauth2/blob/v0.38.0/internal/token.go
	req.SetBasicAuth(url.QueryEscape(s.Creds.ClientID), url.QueryEscape(s.Creds.ClientSecret))
	requestedAt := time.Now()
	resp, err := s.HTTPClient.Do(req)
	if err != nil {
		log.Debugf(ctx, "zerobus token request for %s: %v", s.Table, err)
		return "", s.tokenError(0, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		log.Debugf(ctx, "zerobus token request for %s: HTTP %d: reading the body: %v", s.Table, resp.StatusCode, err)
		return "", s.tokenError(resp.StatusCode, err)
	}
	if resp.StatusCode != http.StatusOK {
		// An error response has no token, so its body is safe to log.
		log.Debugf(ctx, "zerobus token request for %s: HTTP %d: %s", s.Table, resp.StatusCode, body)
		tokenErr := s.tokenError(resp.StatusCode, nil)
		_ = json.Unmarshal(body, &tokenErr.oauth)
		return "", tokenErr
	}
	// expires_in is decoded on its own: a non-integer value must not fail the
	// mint. The token is then used but not cached.
	var r struct {
		AccessToken string          `json:"access_token"`
		ExpiresIn   json.RawMessage `json:"expires_in"`
	}
	decodeErr := json.Unmarshal(body, &r)
	if decodeErr != nil || r.AccessToken == "" {
		tokenErr := s.tokenError(resp.StatusCode, nil)
		tokenErr.decodeErr = decodeErr
		return "", tokenErr
	}
	s.token = r.AccessToken
	var seconds int64
	// Do not store a new token while a failed delete could still remove it.
	if s.useStore() && !s.pendingDelete && json.Unmarshal(r.ExpiresIn, &seconds) == nil && seconds > 0 && seconds <= math.MaxInt64/int64(time.Second) {
		expiry := requestedAt.Add(time.Duration(seconds) * time.Second)
		if time.Until(expiry) > minTokenLifetime {
			// Cache failures do not change the result of the token request.
			err := s.Store.Put(s.cacheKey(), storage.Entry{Token: &oauth2.Token{
				AccessToken: r.AccessToken,
				TokenType:   "Bearer",
				Expiry:      expiry,
			}})
			if err != nil {
				s.reportCacheError(ctx, "put", err)
			}
		}
	}
	return s.token, nil
}

func (s *TokenSource) tokenError(statusCode int, err error) *TokenError {
	return &TokenError{Source: s.Source, Host: s.Host, Table: s.Table, StatusCode: statusCode, Err: err}
}

// GetHeaders implements the SDK HeadersProvider, so the unary client reuses this
// token instead of minting its own.
func (s *TokenSource) GetHeaders(ctx context.Context, tableName string) (map[string]string, error) {
	tok, err := s.Token(ctx)
	if err != nil {
		return nil, err
	}
	return map[string]string{"authorization": "Bearer " + tok, "x-databricks-zerobus-table-name": tableName}, nil
}

// Invalidate implements the SDK HeadersProvider: the server rejected the token,
// so the next GetHeaders deletes it from the store and mints again.
func (s *TokenSource) Invalidate(context.Context, string) {
	s.token = ""
	// Never read a rejected token again, even if deletion fails. Delete on the
	// next Token call because the SDK invokes Invalidate on its receive path.
	s.invalidated, s.pendingDelete = true, true
}

// ValidateTable checks that table has the catalog.schema.table form.
// Whitespace around a name part is a typo, such as the "\r" of a line read on
// Windows: the token request would name a different object and fail as not
// authorized.
func ValidateTable(table string) error {
	parts := strings.Split(table, ".")
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
		return fmt.Errorf("table must be in catalog.schema.table form, got %q", table)
	}
	for _, part := range parts {
		if strings.TrimSpace(part) != part {
			return fmt.Errorf("table name %q has whitespace around a name part. Remove the whitespace", table)
		}
	}
	return nil
}

// authorizationDetails mirrors the request the Zerobus SDKs send (RFC 9396).
func authorizationDetails(table string) (string, error) {
	if err := ValidateTable(table); err != nil {
		return "", err
	}
	parts := strings.Split(table, ".")
	details := []map[string]any{
		{"type": "unity_catalog_privileges", "privileges": []string{"USE CATALOG"}, "object_type": "CATALOG", "object_full_path": parts[0]},
		{"type": "unity_catalog_privileges", "privileges": []string{"USE SCHEMA"}, "object_type": "SCHEMA", "object_full_path": parts[0] + "." + parts[1]},
		{"type": "unity_catalog_privileges", "privileges": []string{"SELECT", "MODIFY"}, "object_type": "TABLE", "object_full_path": table, "operations": []string{"zerobuswrite"}},
	}
	b, err := json.Marshal(details)
	return string(b), err
}

// OAuth error codes from the token endpoint.
// See https://datatracker.ietf.org/doc/html/rfc6749#section-5.2 and RFC 9396.
const (
	oauthInvalidClient               = "invalid_client"
	oauthInvalidGrant                = "invalid_grant"
	oauthAccessDenied                = "access_denied"
	oauthInvalidAuthorizationDetails = "invalid_authorization_details"
)

// TokenError is a failed Zerobus token request. The server answered with an HTTP
// status, or no complete response was read. Its message is built only from typed
// fields; the response body goes to the debug log, not to the user.
type TokenError struct {
	// Source says where the credentials came from, for error messages.
	Source string
	// Host is the workspace URL that the token was requested from.
	Host string
	// Table is the table that the token was requested for.
	Table string
	// StatusCode is the HTTP status, 0 when no response was read.
	StatusCode int
	// Err is set when no complete response was read, so it also covers a body read error.
	Err error
	// decodeErr is the error of a 200 response whose body has no usable access_token.
	// It is kept out of the message, since it could echo the body.
	decodeErr error
	oauth     struct {
		Code        string `json:"error"`
		Description string `json:"error_description"`
	}
}

func (e *TokenError) Unwrap() error { return cmp.Or(e.Err, e.decodeErr) }

// tableGrantsHint is the next step when the service principal may not write to the table.
const tableGrantsHint = "ask the table owner to grant the service principal USE CATALOG, USE SCHEMA, SELECT and MODIFY"

// IsRetryable tells the SDK whether to retry the token request. The SDK's headers
// provider contract retries an error that reports IsRetryable() as true:
// https://github.com/databricks/zerobus-sdk/blob/purego/v0.2.0/purego/zerobus/token.go
// https://github.com/databricks/zerobus-sdk/blob/purego/v0.2.0/purego/zerobus/unary.go
// https://github.com/databricks/zerobus-sdk/blob/purego/v0.2.0/purego/internal/stream/supervisor.go
// A rejected secret or grant fails the same way on every try, so it is final,
// even when its body could not be read and Err is set. So is a workspace or
// proxy host that does not exist, or a certificate that is not valid. A
// throttled, failing or unreachable token endpoint may recover.
func (e *TokenError) IsRetryable() bool {
	return e.exitCode() == ExitUnavailable
}

// isHostNotFound reports a request error for a host name that doesn't exist.
func isHostNotFound(err error) bool {
	dns, ok := errors.AsType[*net.DNSError](err)
	return ok && dns.IsNotFound
}

// isTLSVerificationError reports whether err is a failed TLS certificate
// verification. It is the same test as in libs/ssh/internal/client, which this
// package can't import.
func isTLSVerificationError(err error) bool {
	if _, ok := errors.AsType[*tls.CertificateVerificationError](err); ok {
		return true
	}
	if _, ok := errors.AsType[x509.UnknownAuthorityError](err); ok {
		return true
	}
	if _, ok := errors.AsType[x509.CertificateInvalidError](err); ok {
		return true
	}
	_, ok := errors.AsType[x509.HostnameError](err)
	return ok
}

// The notes point to the debug log, which has the response body or the error.
const (
	debugResponseNote = "Run the command with --debug to see the response"
	debugErrorNote    = "Run the command with --debug to see the error"
)

// tokenFailure is what the ingest command reports about a failed token request.
type tokenFailure struct {
	code int
	// summary says what went wrong.
	summary string
	// fix is the step before the command runs again.
	fix string
	// note is extra help after the fix, or empty.
	note string
}

// Error has no "run again": after a written batch, the ingest command says
// which records to send again instead.
func (e *TokenError) Error() string {
	f := e.classify()
	msg := f.summary + ". " + capitalize(f.fix)
	if f.note != "" {
		msg += ". " + f.note
	}
	return msg
}

// exitCode returns the exit code of the ingest command for this failed request.
func (e *TokenError) exitCode() int {
	return e.classify().code
}

// classify reads the failed request in one place: the exit code and the
// message parts come from the same case. The OAuth error code comes before the
// HTTP status: the token endpoint answers a table that the service principal
// may not use with HTTP 401 and invalid_authorization_details, and a wrong
// secret with HTTP 401 and invalid_client.
func (e *TokenError) classify() tokenFailure {
	switch e.oauth.Code {
	case oauthInvalidClient, oauthInvalidGrant:
		return e.credentialsRejected("")
	case oauthInvalidAuthorizationDetails, oauthAccessDenied:
		return e.notAuthorized("")
	}
	// A 401 or 403 without a known OAuth error can also come from a proxy or an
	// IP access list; the response says which.
	statusNote := "A proxy or an IP access list can also send this. " + debugResponseNote
	if e.Err != nil {
		// The body could not be read, so the debug log has only the error.
		statusNote = debugErrorNote
	}
	network := "check the host in " + e.Source + " and your network connection"
	switch {
	case e.StatusCode == http.StatusUnauthorized:
		return e.credentialsRejected(statusNote)
	case e.StatusCode == http.StatusForbidden:
		return e.notAuthorized(statusNote)
	case isHostNotFound(e.Err):
		// net/http marks a failed connection to the HTTPS_PROXY host with
		// "proxyconnect"; the DNS error then names the proxy, not the workspace.
		if op, ok := errors.AsType[*net.OpError](e.Err); ok && op.Op == "proxyconnect" {
			if dns, ok := errors.AsType[*net.DNSError](op.Err); ok && dns.IsNotFound {
				return tokenFailure{code: ExitConfig, summary: "the proxy host " + dns.Name + " was not found", fix: "check the proxy in the HTTPS_PROXY environment variable", note: debugErrorNote}
			}
		}
		// The host in the profile is wrong: the same request fails again.
		return tokenFailure{code: ExitConfig, summary: "the workspace host " + e.Host + " was not found", fix: network, note: debugErrorNote}
	case isTLSVerificationError(e.Err):
		return tokenFailure{
			code:    ExitConfig,
			summary: "the TLS certificate of the workspace host " + e.Host + " is not valid",
			fix:     network,
			note:    "A proxy that inspects TLS, or a CA certificate that this computer doesn't trust, can also cause this. " + debugErrorNote,
		}
	case e.Err != nil:
		summary := "the Zerobus token request to the workspace host " + e.Host + " failed"
		if netErr, ok := errors.AsType[net.Error](e.Err); ok && netErr.Timeout() {
			summary = "the Zerobus token request to the workspace host " + e.Host + " timed out"
		}
		return tokenFailure{code: ExitUnavailable, summary: summary, fix: network, note: debugErrorNote}
	case e.StatusCode == http.StatusTooManyRequests:
		return tokenFailure{code: ExitUnavailable, summary: "the workspace token endpoint is throttling requests (HTTP 429)", fix: "wait a few minutes"}
	case e.StatusCode >= http.StatusInternalServerError:
		return tokenFailure{code: ExitUnavailable, summary: fmt.Sprintf("the workspace token endpoint failed (HTTP %d)", e.StatusCode), fix: "wait a few minutes"}
	case e.StatusCode == http.StatusOK:
		return tokenFailure{code: 1, summary: "the workspace token endpoint returned no access token", fix: "check the host in " + e.Source}
	}
	summary := fmt.Sprintf("the workspace token endpoint refused the Zerobus token request (HTTP %d", e.StatusCode)
	if e.oauth.Code != "" {
		// A short OAuth error code names the cause; the description is in the debug log.
		summary += ", OAuth error " + truncate(e.oauth.Code, 64)
	}
	return tokenFailure{code: 1, summary: summary + ")", fix: "check the host and the service principal in " + e.Source, note: debugResponseNote}
}

func (e *TokenError) credentialsRejected(note string) tokenFailure {
	return tokenFailure{
		code:    ExitCredentialsRejected,
		summary: "the workspace rejected the client ID or secret in " + e.Source,
		fix:     "fix client_id and client_secret, or create a new secret if it expired",
		note:    note,
	}
}

func (e *TokenError) notAuthorized(note string) tokenFailure {
	return tokenFailure{
		code:    ExitNotAuthorized,
		summary: fmt.Sprintf("the service principal in %s may not write to %s, or the table doesn't exist", e.Source, e.Table),
		fix:     "check the table name, or " + tableGrantsHint,
		note:    note,
	}
}

// capitalize upper-cases the first letter of a message part that starts a sentence.
func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// truncate shortens server text that ends up in a message.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "") + "..."
}
