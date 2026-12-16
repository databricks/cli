package phases

import (
	"errors"
	"net/http"

	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/cli/libs/sdkgo"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/httpclient"
	coreapierr "github.com/databricks/sdk-go/core/apierr"
)

const (
	errorClassUser    = "USER"
	errorClassService = "SERVICE"
)

// IsUserDeployError gives user errors precedence over service errors, ignoring follow-on errors.
func IsUserDeployError(causes []error) bool {
	found := false
	for _, cause := range expandCauses(causes) {
		if _, ok := errors.AsType[logdiag.FollowOnError](cause); ok {
			continue
		}
		if errorClass(cause) == errorClassUser {
			return true
		}
		found = true
	}
	return !found
}

// apiErrorCode returns the error code of a classic or core API error, or "" if it has none.
// Core API errors carry the code only in the HTTP body.
func apiErrorCode(err error) string {
	if apiErr, ok := errors.AsType[*apierr.APIError](err); ok {
		return apiErr.ErrorCode
	}
	if coreErr, ok := errors.AsType[*coreapierr.APIError](err); ok {
		return sdkgo.APIErrorCode(coreErr)
	}
	return ""
}

// expandCauses replaces each CausesError with the causes it carries.
func expandCauses(causes []error) []error {
	var expanded []error
	for _, cause := range causes {
		if multi, ok := errors.AsType[logdiag.CausesError](cause); ok {
			expanded = append(expanded, expandCauses(multi.Causes)...)
			continue
		}
		expanded = append(expanded, cause)
	}
	return expanded
}

// errorClass reports SERVICE for API 5xx, 499, 429 or 408 errors, the canceled sentinel from the
// OAuth token endpoint, SDK inactivity timeouts, specific HTTP/2 and transport failures, and
// unexpected EOF while reading a response body (not while decoding local input). Other errors are
// USER because a wrong host, proxy or certificate can cause network
// failures too. When in doubt it says USER, because the runner shows the customer the
// message of a USER failure and hides a SERVICE one. 501 is USER: the API is not enabled in the
// workspace, which the customer can act on. A logdiag.UserError is USER too.
// REQUEST_LIMIT_EXCEEDED at 429 is USER because the customer must address the quota.
func errorClass(err error) string {
	if err == nil {
		return errorClassUser
	}
	if _, ok := errors.AsType[logdiag.UserError](err); ok {
		return errorClassUser
	}
	status, ok := apiStatus(err)
	if ok {
		if status == http.StatusTooManyRequests && apiErrorCode(err) == "REQUEST_LIMIT_EXCEEDED" {
			return errorClassUser
		}
		if status == retry.StatusCanceled || retry.IsServiceStatus(status) {
			return errorClassService
		}
		return errorClassUser
	}
	_, cutBody := errors.AsType[retry.CutBodyError](err)
	// The OAuth token client reports a 499 as this sentinel without an APIError.
	if cutBody || errors.Is(err, apierr.ErrCancelled) || retry.IsResponseBodyEOF(err) || retry.IsInactivityTimeout(err) ||
		retry.IsConnectionLost(err) || httptransport.IsStreamError(err) || retry.IsTransientReadTransport(err) {
		return errorClassService
	}
	return errorClassUser
}

// apiStatus returns the HTTP status of an API or OAuth error.
func apiStatus(err error) (int, bool) {
	if apiErr, ok := errors.AsType[*apierr.APIError](err); ok {
		return apiErr.StatusCode, true
	}
	if coreErr, ok := errors.AsType[*coreapierr.APIError](err); ok {
		return coreErr.HTTPStatusCode(), true
	}
	if httpErr, ok := errors.AsType[*httpclient.HttpError](err); ok {
		return httpErr.HTTPStatusCode(), true
	}
	return retry.OAuthTokenStatus(err)
}
