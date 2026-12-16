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
// feedback` for err: an invariant failure, or a server error (5xx) from the API.
// Every 4xx is the user's input, access or the service's limits, so it stays
// quiet, as does any other error.
func suggestsFeedback(err error) bool {
	if _, ok := errors.AsType[*InvariantError](err); ok {
		return true
	}
	apiErr, ok := errors.AsType[*apierr.APIError](err)
	return ok && apiErr.StatusCode >= http.StatusInternalServerError
}
