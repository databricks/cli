package sdkgo

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/databricks/cli/libs/diag"
	sdkgoapierr "github.com/databricks/sdk-go/core/apierr"
)

// describedError replaces the text of an error while keeping it unwrappable.
type describedError struct {
	msg string
	err error
}

func (e *describedError) Error() string { return e.msg }
func (e *describedError) Unwrap() error { return e.err }

// DescribeAPIError gives an API error of the modular Go SDK (github.com/databricks/sdk-go)
// the text of a classic one: its message, or, when it has none, the description of
// describeEmptyAPIError in cmd/root. The text is built from the error's parts, since
// sdk-go's own text uses different formatting.
//
// Only the error itself is described: a wrapper's own text says something about the failure.
func DescribeAPIError(err error) error {
	apiErr, ok := err.(*sdkgoapierr.APIError) //nolint:errorlint // Only the error itself, as a wrapper keeps its text.
	if !ok {
		return err
	}
	if HasAPIErrorMessage(apiErr) {
		return &describedError{msg: apiErr.Message(), err: err}
	}
	// HTTPStatusCode is -1 for an error that no HTTP response made, which has no status.
	if apiErr.HTTPStatusCode() < 0 {
		return err
	}

	desc := "API request failed with " + diag.FormatHTTPStatus(apiErr.HTTPStatusCode())
	if code := APIErrorCode(apiErr); code != "" {
		desc += " (" + code + ")"
	}
	if method, path := apiErr.HTTPMethod(), apiErr.HTTPPath(); method != "" && path != "" {
		desc += " from " + diag.FormatEndpoint(method, path)
	}
	return &describedError{msg: desc, err: err}
}

// HasAPIErrorMessage reports whether an API error of the modular Go SDK
// (github.com/databricks/sdk-go) has a non-whitespace message to print.
func HasAPIErrorMessage(apiErr *sdkgoapierr.APIError) bool {
	return strings.TrimSpace(apiErr.Message()) != ""
}

// APIErrorCode returns the error_code of the JSON body of an sdk-go API error as the
// classic SDK formats it, or "" when the body has none. sdk-go keeps only the canonical
// code that it maps the error_code to. Like the classic SDK (standardErrorParser in
// apierr/errors.go), it formats the decoded JSON value with %v, so a legacy API's integer
// code reads as a number, such as 400.
func APIErrorCode(apiErr *sdkgoapierr.APIError) string {
	var body struct {
		ErrorCode any `json:"error_code"`
	}
	if json.Unmarshal(apiErr.HTTPBody(), &body) != nil || body.ErrorCode == nil {
		return ""
	}
	return fmt.Sprint(body.ErrorCode)
}
