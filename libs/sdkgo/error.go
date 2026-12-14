package sdkgo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	cliauth "github.com/databricks/cli/libs/auth"
	"github.com/databricks/cli/libs/cmdctx"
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

// formatCommandError gives an error returned by a modular command's RunE the text the CLI
// prints for a classic one: it puts the classic decode error in place of sdk-go's, strips
// the *url.Error net/http adds around a transport error, replaces sdk-go's placeholder
// APIError text with the message or status/code description, and adds the auth guidance
// to a 401 or 403 when a config is on ctx.
func formatCommandError(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	err = replaceDecodeError(ctx, err)
	err = unwrapTransportError(err)
	err = describeAPIError(err)
	if cmdctx.HasConfigUsed(ctx) {
		if apiErr, ok := errors.AsType[*sdkgoapierr.APIError](err); ok {
			cfg := cmdctx.ConfigUsed(ctx)
			err = cliauth.EnrichAuthStatusError(ctx, cfg, apiErr.HTTPStatusCode(), err)
		}
	}
	return err
}

// describeAPIError gives an API error of the modular Go SDK (github.com/databricks/sdk-go)
// the text of a classic one: its message, or, when it has none, the description of
// describeEmptyAPIError in cmd/root. The text is built from the error's parts, since
// sdk-go's own text is a placeholder.
//
// Only the error itself is described: a wrapper's own text says something about the failure.
func describeAPIError(err error) error {
	apiErr, ok := err.(*sdkgoapierr.APIError) //nolint:errorlint // Only the error itself, as a wrapper keeps its text.
	if !ok {
		return err
	}
	if msg := apiErr.Message(); strings.TrimSpace(msg) != "" {
		return &describedError{msg: msg, err: err}
	}
	// HTTPStatusCode is -1 for an error that no HTTP response made, which has no status.
	if apiErr.HTTPStatusCode() < 0 {
		return err
	}

	desc := "API request failed with " + diag.FormatHTTPStatus(apiErr.HTTPStatusCode())
	if code := sdkGoErrorCode(apiErr); code != "" {
		desc += " (" + code + ")"
	}
	if method, path := apiErr.HTTPMethod(), apiErr.HTTPPath(); method != "" && path != "" {
		desc += " from " + method + " " + path
	}
	return &describedError{msg: desc, err: err}
}

// sdkGoErrorCode returns the error_code of the JSON body of an sdk-go API error as the
// classic SDK formats it, or "" when the body has none. sdk-go keeps only the canonical
// code that it maps the error_code to. Like the classic SDK (standardErrorParser in
// apierr/errors.go), it formats the decoded JSON value with %v, so a legacy API's integer
// code reads as a number, such as 400.
func sdkGoErrorCode(apiErr *sdkgoapierr.APIError) string {
	var body struct {
		ErrorCode any `json:"error_code"`
	}
	if json.Unmarshal(apiErr.HTTPBody(), &body) != nil || body.ErrorCode == nil {
		return ""
	}
	return fmt.Sprint(body.ErrorCode)
}
