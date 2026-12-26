package aircmd

import (
	"errors"
	"strings"

	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/databricks-sdk-go/apierr"
)

// emptyAPIError is an API error described in its place, which still unwraps to it.
type emptyAPIError struct {
	msg string
	err error
}

func (e *emptyAPIError) Error() string { return e.msg }
func (e *emptyAPIError) Unwrap() error { return e.err }

// describeEmptyAPIError fills in an API error whose response had no "message"
// field: the status, the code and the request, in place of the SDK's empty text.
// The model commands wrap API errors in text ending in ": %w", which the root
// command's own description of an empty error never reaches, so they call this on
// the error before wrapping it. An error with text of its own, and a nil error,
// are returned as they are.
//
// TODO: share one function with cmd/root, whose describeEmptyAPIError this copies.
func describeEmptyAPIError(err error) error {
	if err == nil || strings.TrimSpace(err.Error()) != "" {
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
	return &emptyAPIError{msg: desc, err: err}
}
