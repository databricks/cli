package diag

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/databricks/databricks-sdk-go/apierr"
)

func FormatAPIErrorSummary(e error) string {
	apiErr, ok := errors.AsType[*apierr.APIError](e)
	if !ok {
		return e.Error()
	}
	extra := strings.TrimSpace(fmt.Sprintf("%d %s", apiErr.StatusCode, apiErr.ErrorCode))
	return e.Error() + " (" + extra + ")"
}

func FormatAPIErrorDetails(e error) string {
	apiErr, ok := errors.AsType[*apierr.APIError](e)
	if !ok {
		return ""
	}

	endpoint := "n/a"
	httpStatus := ""
	w := apiErr.ResponseWrapper
	if w != nil {
		resp := w.Response
		if resp != nil {
			httpStatus = resp.Status
			req := resp.Request
			if req != nil {
				endpoint = fmt.Sprintf("%s %s", req.Method, req.URL)
			}
		}
	}
	if len(httpStatus) == 0 {
		httpStatus = strconv.Itoa(apiErr.StatusCode)
	}
	return fmt.Sprintf("Endpoint: %s\nHTTP Status: %s\nAPI error_code: %s\nAPI message: %s", endpoint, httpStatus, apiErr.ErrorCode, apiErr.Message)
}

// FormatAPIErrorStatus returns the HTTP status of an API error, e.g. "500 Internal Server Error".
func FormatAPIErrorStatus(apiErr *apierr.APIError) string {
	return FormatHTTPStatus(apiErr.StatusCode)
}

// FormatHTTPStatus returns an HTTP status code with its status text, e.g. "500 Internal Server Error".
func FormatHTTPStatus(statusCode int) string {
	status := strconv.Itoa(statusCode)
	// Non-standard codes such as 499 have no status text.
	if text := http.StatusText(statusCode); text != "" {
		status += " " + text
	}
	return status
}

// FormatAPIErrorEndpoint returns the method and path of the request that failed, e.g.
// "GET /api/2.0/clusters/get", or "" if the error carries no request.
func FormatAPIErrorEndpoint(apiErr *apierr.APIError) string {
	rw := apiErr.ResponseWrapper
	if rw == nil || rw.Response == nil || rw.Response.Request == nil {
		return ""
	}
	req := rw.Response.Request
	return FormatEndpoint(req.Method, req.URL.Path)
}

// FormatEndpoint returns a request's method and path, e.g. "GET /api/2.0/clusters/get".
func FormatEndpoint(method, path string) string {
	return method + " " + path
}

// safeErrorCodes are the canonical platform error codes, as mapped by the SDK's
// apierr package (error_mapping.go). Any service can set error_code, so only
// these are reported to telemetry; for any other code only the status is.
var safeErrorCodes = map[string]bool{
	"BAD_REQUEST":             true,
	"UNAUTHENTICATED":         true,
	"PERMISSION_DENIED":       true,
	"NOT_FOUND":               true,
	"RESOURCE_CONFLICT":       true,
	"TOO_MANY_REQUESTS":       true,
	"CANCELLED":               true,
	"INTERNAL_ERROR":          true,
	"NOT_IMPLEMENTED":         true,
	"TEMPORARILY_UNAVAILABLE": true,
	"DEADLINE_EXCEEDED":       true,
	"INVALID_STATE":           true,
	"INVALID_PARAMETER_VALUE": true,
	"RESOURCE_DOES_NOT_EXIST": true,
	"ABORTED":                 true,
	"ALREADY_EXISTS":          true,
	"RESOURCE_ALREADY_EXISTS": true,
	"RESOURCE_EXHAUSTED":      true,
	"REQUEST_LIMIT_EXCEEDED":  true,
	"UNKNOWN":                 true,
	"DATA_LOSS":               true,
}

// SafeAPIErrorDescription returns the HTTP status and error code of the API error
// in err's chain (e.g. "403 PERMISSION_DENIED"), or "" when there is none. The
// API error's message is left out: it echoes resource names, paths and
// principals back to the caller.
func SafeAPIErrorDescription(err error) string {
	apiErr, ok := errors.AsType[*apierr.APIError](err)
	if !ok {
		return ""
	}

	var parts []string
	if apiErr.StatusCode != 0 {
		parts = append(parts, strconv.Itoa(apiErr.StatusCode))
	}
	if safeErrorCodes[apiErr.ErrorCode] {
		parts = append(parts, apiErr.ErrorCode)
	}
	return strings.Join(parts, " ")
}
