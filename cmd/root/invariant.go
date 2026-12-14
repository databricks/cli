package root

import (
	"errors"
	"net/http"

	"github.com/databricks/databricks-sdk-go/apierr"
)

// InvariantError marks an error as a defect of the CLI itself, as opposed to a
// failure of the user's input, configuration or workspace. Wrap an error only
// where the CLI can establish that it broke its own invariant; leave any other
// error as is.
type InvariantError struct {
	Err error
}

func (e *InvariantError) Error() string { return e.Err.Error() }

func (e *InvariantError) Unwrap() error { return e.Err }

// suggestsFeedback reports whether a coding agent is pointed at `databricks
// feedback` for err: an invariant failure, or an error from the API. Auth
// failures (401, 403) and a missing resource (404) are not: the user fixes them
// by logging in, getting access or correcting an ID. Every other error is the
// user's input or environment, and stays quiet. Commands that print their
// errors and return [ErrAlreadyPrinted] (bundle commands) hide the API error
// from this check.
func suggestsFeedback(err error) bool {
	if _, ok := errors.AsType[*InvariantError](err); ok {
		return true
	}
	apiErr, ok := errors.AsType[*apierr.APIError](err)
	if !ok {
		return false
	}
	switch apiErr.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound:
		return false
	}
	return true
}
