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

// ExitStatus returns the process exit status for err: 0 for nil, the Status of the first *ExitStatusError in its
// chain, and otherwise the code its chain maps to (exitcode.FromError).
func ExitStatus(err error) int {
	if es, ok := errors.AsType[*ExitStatusError](err); ok {
		return es.Status
	}
	// A U2M login that is missing or expired, checked here because libs/exitcode cannot import libs/auth/u2m: u2m
	// depends on libs/diag, which depends on libs/exitcode.
	if u2m.NeedsLogin(err) {
		return exitcode.Auth
	}
	return exitcode.FromError(err)
}
