package sdkgo

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/common"
	"github.com/databricks/databricks-sdk-go/logger"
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
// the text that the classic SDK gives the same response (see classicAPIError), or, when
// that text is empty, the description of describeEmptyAPIError in cmd/root.
//
// Only the error itself is described: a wrapper's own text says something about the failure.
func DescribeAPIError(ctx context.Context, err error) error {
	apiErr, ok := err.(*sdkgoapierr.APIError) //nolint:errorlint // Only the error itself, as a wrapper keeps its text.
	if !ok {
		return err
	}
	classic := classicAPIError(ctx, apiErr)
	if classic == nil {
		return err
	}
	if strings.TrimSpace(classic.Message) != "" {
		return &describedError{msg: classic.Message, err: err}
	}

	desc := "API request failed with " + diag.FormatHTTPStatus(apiErr.HTTPStatusCode())
	// The classic SDK formats a missing error_code as "<nil>".
	if code := classic.ErrorCode; code != "" && code != "<nil>" {
		desc += " (" + code + ")"
	}
	if method, path := apiErr.HTTPMethod(), apiErr.HTTPPath(); method != "" && path != "" {
		desc += " from " + diag.FormatEndpoint(method, path)
	}
	return &describedError{msg: desc, err: err}
}

// classicError returns err, the error of an sdk-go call, with the text that the classic
// SDK gives the same failure, for a command that wraps it in its own text: an API error
// reads as the classic SDK's message for its response, even an empty one, and an error of
// the classic client comes out of the *url.Error that net/http adds.
func classicError(ctx context.Context, err error) error {
	err = UnwrapTransportError(err)
	apiErr, ok := err.(*sdkgoapierr.APIError) //nolint:errorlint // Only the error itself, as a wrapper keeps its text.
	if !ok {
		return err
	}
	classic := classicAPIError(ctx, apiErr)
	if classic == nil {
		return err
	}
	return &describedError{msg: classic.Message, err: err}
}

// classicAPIError returns the error that the classic SDK makes of the response that
// apiErr holds, by running the classic SDK's own parser on its status, headers, body and
// request, or nil when apiErr holds no such response. sdk-go reads a message only from
// the JSON fields message, error, detail and scimType. The classic parser puts error over
// message and scimType before detail, also reads CODE: message text and HTML <pre>, and
// falls back to the body, or to the status text when the body is empty.
func classicAPIError(ctx context.Context, apiErr *sdkgoapierr.APIError) *apierr.APIError {
	status := apiErr.HTTPStatusCode()
	// HTTPStatusCode is -1 for an error that no HTTP response made, and the classic SDK
	// makes an API error only of a status of 400 or above.
	if status < http.StatusBadRequest {
		return nil
	}
	resp := &http.Response{
		// sdk-go doesn't keep the status line, whose text the classic parser of an HTML
		// body reads.
		Status:     diag.FormatHTTPStatus(status),
		StatusCode: status,
		Header:     apiErr.HTTPHeader(),
		Request: &http.Request{
			Method: apiErr.HTTPMethod(),
			URL:    &url.URL{Path: apiErr.HTTPPath()},
		},
	}
	// The classic client already logged its own parse of this response.
	ctx = logger.NewContext(ctx, &logger.SimpleLogger{Level: logger.LevelError + 1})
	err := apierr.GetAPIError(ctx, common.ResponseWrapper{
		ReadCloser: io.NopCloser(bytes.NewReader(apiErr.HTTPBody())),
		Response:   resp,
	})
	classic, _ := errors.AsType[*apierr.APIError](err)
	return classic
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
