package root

import (
	"errors"

	"github.com/databricks/cli/libs/auth/u2m"
	"github.com/databricks/cli/libs/exitcode"
)

// ErrAlreadyPrinted is not printed to the user. It's used to signal that the command should exit with an error,
// but the error message was already printed.
var ErrAlreadyPrinted = errors.New("AlreadyPrinted")

// ExitStatusError is an error that exits the process with Status instead of the code its error chain maps to
// (libs/exitcode). A command whose failures need a status of their own returns it; `serve` exits 2 for a binding
// or auth failure. Execute also uses it to carry the status of a failure it already printed.
type ExitStatusError struct {
	Status int
	Err    error
}

func (e *ExitStatusError) Error() string { return e.Err.Error() }

func (e *ExitStatusError) Unwrap() error { return e.Err }

// AlreadyPrinted returns the error for a command that printed its failure, cause, itself: it exits with the status of
// cause, and root neither prints it again nor reads anything else from it, as for ErrAlreadyPrinted alone.
func AlreadyPrinted(cause error) error {
	// A failure exits non-zero even if cause is nil, as ErrAlreadyPrinted always did.
	return &ExitStatusError{Status: max(ExitStatus(cause), exitcode.Failure), Err: ErrAlreadyPrinted}
}

// ExitStatus returns the process exit status for err: 0 for nil, the Status of the first *ExitStatusError in its
// chain, and otherwise the code its chain maps to (exitcode.FromError).
func ExitStatus(err error) int {
	if es, ok := errors.AsType[*ExitStatusError](err); ok {
		return es.Status
	}
	return classify(err)
}

// classify returns the code err's chain maps to. A missing or expired U2M login is checked here, as libs/exitcode
// cannot import libs/auth/u2m, and before the HTTP status: a rejected refresh token is an HTTP 400 from the token
// endpoint, which needs a login rather than a different request.
func classify(err error) int {
	// Each joined failure classified as a whole, so that one needing a login does not outrank the others.
	if joined := exitcode.Joined(err); joined != nil {
		return exitcode.Lowest(joined, ExitStatus)
	}
	if u2m.NeedsLogin(err) {
		return exitcode.Auth
	}
	return exitcode.FromError(err)
}
