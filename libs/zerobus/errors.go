package zerobus

import (
	"errors"
	"fmt"
	"net"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Exit codes of `databricks ingest`, one per failure class, so a
// script or an agent can branch without parsing the message. The command help
// lists them.
const (
	// ExitConfig is a configuration error: the endpoint is invalid or can't be built;
	// --endpoint and --region are both set; the region is invalid; the workspace host
	// is not in a public Databricks cloud; the profile is an account profile or has
	// no host; --target or --environment is set; the command runs in a bundle
	// directory without --profile; or the profile can't be loaded.
	ExitConfig = 10
	// ExitNoCredentials is a profile that is not an OAuth M2M (service principal)
	// profile, or credentials set in environment variables.
	ExitNoCredentials = 11
	// ExitCredentialsRejected is a service principal client ID or secret that was rejected.
	ExitCredentialsRejected = 12
	// ExitNotAuthorized is a service principal that may not write to the table, or a
	// table that doesn't exist.
	ExitNotAuthorized = 13
	// ExitTableNotFound is a table that doesn't exist, as reported by Zerobus after
	// the token was issued.
	ExitTableNotFound = 14
	// ExitInvalidInput is invalid input, or a record the server rejected. Nothing from
	// the failed batch was written.
	ExitInvalidInput = 15
	// ExitPartiallyWritten is a failure after earlier batches were written. The failed
	// batch was not written or may or may not have been written, and the rest were not sent.
	ExitPartiallyWritten = 16
	// ExitUnavailable is a service, token endpoint or workspace lookup that stayed
	// unavailable, throttled or unreachable after retries.
	ExitUnavailable = 17
)

// ExitError attaches an exit code to an error. The ingest command exits with it.
type ExitError struct {
	// Code is the process exit code.
	Code int
	// Err is the wrapped error.
	Err error
}

func (e *ExitError) Error() string { return e.Err.Error() }
func (e *ExitError) Unwrap() error { return e.Err }

// WithExit wraps err with an exit code; a nil err stays nil.
func WithExit(code int, err error) error {
	if err == nil {
		return nil
	}
	return &ExitError{Code: code, Err: err}
}

// ingestExitCode maps a failed batch to an exit code from the token error or
// the gRPC status that the SDK unary client returned.
func ingestExitCode(err error) int {
	if tokenErr, ok := errors.AsType[*TokenError](err); ok {
		return tokenErr.exitCode()
	}
	switch status.Code(err) {
	case codes.InvalidArgument, codes.OutOfRange, codes.FailedPrecondition:
		return ExitInvalidInput
	case codes.NotFound:
		return ExitTableNotFound
	case codes.PermissionDenied, codes.Unauthenticated:
		return ExitNotAuthorized
	case codes.Unavailable, codes.ResourceExhausted, codes.DeadlineExceeded, codes.Aborted, codes.Internal:
		return ExitUnavailable
	default:
		return 1
	}
}

// serverHint returns the next step for a batch the server rejected with a gRPC
// error, by exit code. The server's gRPC errors say only what failed, not what to do.
func serverHint(code int) string {
	switch code {
	case ExitNotAuthorized:
		return "Check the table name, and " + tableGrantsHint
	case ExitTableNotFound:
		return "Check the table name and run again"
	case ExitInvalidInput:
		return "Fix the input and run again"
	}
	return ""
}

// WithHint appends hint to err and keeps its exit code.
func WithHint(err error, hint string) error {
	if err == nil {
		return nil
	}
	code := 1
	if exit, ok := errors.AsType[*ExitError](err); ok {
		code = exit.Code
	}
	return &ExitError{Code: code, Err: fmt.Errorf("%w. %s", err, hint)}
}

// IsUnavailable reports whether err means the endpoint couldn't be reached or
// stayed unavailable, which is how a wrong endpoint shows up.
func IsUnavailable(err error) bool {
	if exit, ok := errors.AsType[*ExitError](err); ok && exit.Code == ExitUnavailable {
		return true
	}
	_, dns := errors.AsType[*net.DNSError](err)
	_, op := errors.AsType[*net.OpError](err)
	return dns || op
}
