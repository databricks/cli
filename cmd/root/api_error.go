package root

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/databricks-sdk-go/apierr"
	sdkgoapierr "github.com/databricks/sdk-go/core/apierr"
)

// describedError replaces the text of an error while keeping it unwrappable.
type describedError struct {
	msg string
	err error
}

func (e *describedError) Error() string { return e.msg }
func (e *describedError) Unwrap() error { return e.err }

// describeEmptyAPIError fills in an API error whose response had no "message" field.
// The SDK then leaves the message empty and the CLI would print a bare "Error: ",
// which says nothing about which request failed or how.
//
// Only an error that would print as nothing at all is described; wrappers that add
// their own text already say something about the failure.
func describeEmptyAPIError(err error) error {
	if strings.TrimSpace(err.Error()) != "" {
		return err
	}
	apiErr, ok := errors.AsType[*apierr.APIError](err)
	if !ok {
		return err
	}

	desc := "API request failed with " + diag.FormatAPIErrorStatus(apiErr)
	// The SDK formats a missing error_code as "<nil>".
	if code := apiErr.ErrorCode; code != "" && code != "<nil>" {
		desc += " (" + code + ")"
	}
	if endpoint := diag.FormatAPIErrorEndpoint(apiErr); endpoint != "" {
		desc += " from " + endpoint
	}
	return &describedError{msg: desc, err: err}
}

// describeSDKGoAPIError gives an API error of the modular Go SDK (github.com/databricks/sdk-go)
// the text of a classic one: its message, or, when it has none, the description of
// describeEmptyAPIError. sdk-go's error carries no request, so that description names no
// endpoint. The text is built from the error's parts, since sdk-go's own text is a placeholder.
//
// Only the error itself is described: a wrapper's own text says something about the failure.
func describeSDKGoAPIError(err error) error {
	apiErr, ok := err.(*sdkgoapierr.APIError) //nolint:errorlint // Only the error itself, as a wrapper keeps its text.
	if !ok {
		return err
	}
	if msg := apiErr.Message(); strings.TrimSpace(msg) != "" {
		return &describedError{msg: msg, err: err}
	}

	desc := "API request failed with " + diag.FormatHTTPStatus(apiErr.HTTPStatusCode())
	if code := sdkGoErrorCode(apiErr); code != "" {
		desc += " (" + code + ")"
	}
	return &describedError{msg: desc, err: err}
}

// sdkGoErrorCode returns the error_code of the JSON body of an sdk-go API error as the classic
// SDK reads it, a string or a legacy API's integer, or "" when the body has none. sdk-go keeps
// only the canonical code that it maps the error_code to.
func sdkGoErrorCode(apiErr *sdkgoapierr.APIError) string {
	var body struct {
		ErrorCode any `json:"error_code"`
	}
	if json.Unmarshal(apiErr.HTTPBody(), &body) != nil || body.ErrorCode == nil {
		return ""
	}
	return fmt.Sprint(body.ErrorCode)
}
