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
