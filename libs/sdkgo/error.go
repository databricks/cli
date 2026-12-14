package sdkgo

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"

	cliauth "github.com/databricks/cli/libs/auth"
	"github.com/databricks/cli/libs/cmdctx"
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

// formatCommandError gives the error of a modular command's RunE the text that the
// classic SDK gives the same failure (see classicError). When that text is empty, it
// describes the error by its status, error_code and request, as describeEmptyAPIError in
// cmd/root does. With a config on ctx, it adds the auth guidance to a 401 or 403.
func formatCommandError(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	err = classicError(ctx, err)
	err = describeEmptyAPIError(ctx, err)
	if cmdctx.HasConfigUsed(ctx) {
		if apiErr, ok := errors.AsType[*sdkgoapierr.APIError](err); ok {
			cfg := cmdctx.ConfigUsed(ctx)
			err = cliauth.EnrichAuthStatusError(ctx, cfg, apiErr.HTTPStatusCode(), err)
		}
	}
	return err
}

// classicError returns err, the error of an sdk-go call, with the text that the classic
// SDK gives the same failure: an API error reads as the classic SDK's message for its
// response, and an error of the classic client comes out of the *url.Error that net/http
// adds. A wrapper of either comes back as is, since its text is built, so a command calls
// this before it wraps an error in its own text.
func classicError(ctx context.Context, err error) error {
	err = unwrapTransportError(err)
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

// describeEmptyAPIError describes an error that prints as nothing and holds an sdk-go API
// error, as describeEmptyAPIError in cmd/root describes a classic one: by its status, the
// error_code of its body and its request. A wrapper's own text already says something
// about the failure, so only an error that prints as nothing is described.
func describeEmptyAPIError(ctx context.Context, err error) error {
	if strings.TrimSpace(err.Error()) != "" {
		return err
	}
	apiErr, ok := errors.AsType[*sdkgoapierr.APIError](err)
	if !ok {
		return err
	}
	classic := classicAPIError(ctx, apiErr)
	if classic == nil {
		return err
	}

	desc := "API request failed with " + diag.FormatHTTPStatus(apiErr.HTTPStatusCode())
	// The classic SDK formats a missing error_code as "<nil>".
	if code := classic.ErrorCode; code != "" && code != "<nil>" {
		desc += " (" + code + ")"
	}
	if method, path := apiErr.HTTPMethod(), apiErr.HTTPPath(); method != "" && path != "" {
		desc += " from " + method + " " + path
	}
	return &describedError{msg: desc, err: err}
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
