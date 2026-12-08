package diag

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/databricks/databricks-sdk-go/apierr"
	sdkgoapierr "github.com/databricks/sdk-go/core/apierr"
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

// HasSDKGoErrorMessage reports whether an API error of the modular Go SDK
// (github.com/databricks/sdk-go) has a message to print. A message of only whitespace would
// print as nothing, so the CLI describes such an error as one without a message.
func HasSDKGoErrorMessage(apiErr *sdkgoapierr.APIError) bool {
	return strings.TrimSpace(apiErr.Message()) != ""
}

// SDKGoErrorCode returns the error_code of the JSON body of an API error of the modular Go SDK
// (github.com/databricks/sdk-go) as the classic SDK formats it, or "" when the body has none.
// sdk-go keeps only the canonical code that it maps the error_code to. Like the classic SDK
// (standardErrorParser in apierr/errors.go), it prints the decoded JSON value with %v, so a
// legacy API's integer code reads as a number, such as 400.
func SDKGoErrorCode(apiErr *sdkgoapierr.APIError) string {
	var body struct {
		ErrorCode any `json:"error_code"`
	}
	if json.Unmarshal(apiErr.HTTPBody(), &body) != nil || body.ErrorCode == nil {
		return ""
	}
	return fmt.Sprint(body.ErrorCode)
}

// FormatAPIErrorEndpoint returns the method and path of the request that failed, e.g.
// "GET /api/2.0/clusters/get", or "" if the error carries no request.
func FormatAPIErrorEndpoint(apiErr *apierr.APIError) string {
	rw := apiErr.ResponseWrapper
	if rw == nil || rw.Response == nil || rw.Response.Request == nil {
		return ""
	}
	req := rw.Response.Request
	return req.Method + " " + req.URL.Path
}
