package u2m

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/databricks/cli/libs/auth/storage"
	"github.com/databricks/databricks-sdk-go/httpclient"
	"golang.org/x/oauth2"
)

// TokenHostMismatchError is returned from PersistentAuth's Token() when the
// cached token under the cache key cannot be shown to be issued for the host
// the OAuthArgument names. The key is a profile name, and the same name can
// point at different hosts in different config files, or be re-pointed after
// the login; the token must then not be sent to the host the profile names now.
type TokenHostMismatchError struct {
	// Key is the cache key, normally the profile name.
	Key string
	// StoredHost is the host key the entry records, or "" for an entry written
	// by a CLI version that recorded none.
	StoredHost string
	// Issuer is the host the token is known to be issued for: StoredHost, or
	// the issuer claim of the access token when the entry records no host.
	// "" when neither is known.
	Issuer string
	// Host is the host key the token was requested for.
	Host string
}

func (e *TokenHostMismatchError) Error() string {
	login := fmt.Sprintf("run `databricks auth login --profile %s` to log in to the host the profile names now", e.Key)
	if e.Issuer == "" {
		return fmt.Sprintf("cached token for %q records no host and cannot be verified for %s; %s", e.Key, e.Host, login)
	}
	return fmt.Sprintf("cached token for %q was issued for %s, not %s; %s", e.Key, e.Issuer, e.Host, login)
}

// ErrMissingRefreshToken is returned when a token refresh is requested but the
// cached OAuth token does not include a refresh token.
var ErrMissingRefreshToken = errors.New("cached token has no refresh token")

// ErrRefreshDisabled is returned from PersistentAuth's Token() when the cached
// access token is expired and [WithoutRefresh] forbids refreshing it.
var ErrRefreshDisabled = errors.New("cached token is expired and refresh is disabled")

// InvalidRefreshTokenError is returned from PersistentAuth's Token() and
// ForceRefreshToken() methods when a token refresh is attempted and the cached
// refresh token is invalid.
type InvalidRefreshTokenError struct {
	error
}

// NeedsLogin reports whether err is a U2M token failure that running
// `databricks auth login` fixes: an invalid refresh token, no cached token
// (including a pending device-code login), a cached token without a refresh
// token, or an HTTP 400 or 401 `invalid_grant` response. 5xx `invalid_grant`
// responses are excluded because a server failure does not indicate a revoked
// grant.
func NeedsLogin(err error) bool {
	if _, ok := errors.AsType[*InvalidRefreshTokenError](err); ok {
		return true
	}
	if errors.Is(err, storage.ErrNotFound) || errors.Is(err, ErrMissingRefreshToken) {
		return true
	}
	if oauthErr, ok := errors.AsType[*oauthResponseError](err); ok {
		return (oauthErr.status == http.StatusBadRequest || oauthErr.status == http.StatusUnauthorized) &&
			oauthErr.code == "invalid_grant"
	}
	return false
}

// oauthError extracts the RFC 6749 §5.2 error response from err so that users
// see the server's explanation instead of a raw HTTP response body.
func oauthError(err error) error {
	status, code, description := oauthErrorResponse(err)
	if code == "" {
		return err
	}
	return &oauthResponseError{status: status, code: code, description: description, err: err}
}

// oauthResponseError shows an RFC 6749 §5.2 error response and keeps the
// error that carried it, so that callers can still inspect the HTTP response.
type oauthResponseError struct {
	status      int
	code        string
	description string
	err         error
}

func (e *oauthResponseError) Error() string {
	return fmt.Sprintf("%s (error code: %s)", e.description, e.code)
}

func (e *oauthResponseError) Unwrap() error {
	return e.err
}

// oauthErrorResponse returns the HTTP status code, and the error code and
// description of the RFC 6749 §5.2 error response carried by err. The status
// is 0 if err does not carry an HTTP response, and the code is empty if err
// does not carry an error response.
func oauthErrorResponse(err error) (status int, code, description string) {
	// The default RoundTripper of httpclient.ApiClient returns an error for
	// non-2xx responses, so the oauth2 library never parses the body itself.
	if httpErr, ok := errors.AsType[*httpclient.HttpError](err); ok {
		var resp struct {
			Error            string `json:"error"`
			ErrorDescription string `json:"error_description"`
		}
		if json.Unmarshal([]byte(httpErr.Message), &resp) != nil {
			return httpErr.StatusCode, "", ""
		}
		return httpErr.StatusCode, resp.Error, resp.ErrorDescription
	}
	if retrieveErr, ok := errors.AsType[*oauth2.RetrieveError](err); ok {
		return retrieveErr.Response.StatusCode, retrieveErr.ErrorCode, retrieveErr.ErrorDescription
	}
	return 0, "", ""
}
