package zerobus

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"

	sdk "github.com/databricks/zerobus-sdk/purego/zerobus"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Exit codes of `databricks zerobus ingest`, one per failure class, so a
// script or an agent can branch without parsing the message. The command help
// lists them.
const (
	// ExitConfig is a configuration error; the command help lists the cases.
	ExitConfig = 10
	// ExitNoCredentials is a profile that is not an OAuth M2M (service principal)
	// profile, or a credential that comes from an environment variable.
	ExitNoCredentials = 11
	// ExitCredentialsRejected is a service principal client ID or secret that was rejected.
	// No batch was confirmed written when this is the final exit code.
	ExitCredentialsRejected = 12
	// ExitNotAuthorized is a service principal that may not write to the table, or a
	// table that does not exist. The failed batch was not written; later batches are not sent.
	ExitNotAuthorized = 13
	// ExitTableNotFound is a table that doesn't exist, as reported by Zerobus after
	// the token was issued. The failed batch was not written; later batches are not sent.
	ExitTableNotFound = 14
	// ExitInvalidInput is invalid input, or a record the server rejected. A rejected
	// batch was not written, and the command tries later batches.
	ExitInvalidInput = 15
	// ExitPartiallyWritten means at least one batch was written and at least one failed
	// or was not sent, or failed batches had different exit codes and none was written.
	ExitPartiallyWritten = 16
	// ExitUnavailable is a service or token endpoint that stayed unavailable,
	// throttled or unreachable after retries. After two batches in a row fail with 17,
	// the command stops. A failed service request may or may not have been written;
	// a token failure was not sent.
	ExitUnavailable = 17
)

// BatchFailure records a failed batch and its cause.
type BatchFailure struct {
	// Batch is the 1-based batch number.
	Batch int
	// First and Last are the 1-based input record positions.
	First int
	Last  int
	// Code is the exit code for this batch.
	Code int
	// Rejected is true when the batch is known not to have been written.
	Rejected bool
	// Outcome distinguishes an unsent batch from a server rejection.
	Outcome BatchOutcome
	// Message is the line reported for this failure.
	Message string
	// Err is the cause of the failure.
	Err error
}

// BatchesError summarizes the failures from a multi-batch ingest. Error() is the
// summary line only. The causes are in Failures, and BatchesError does not unwrap.
type BatchesError struct {
	// Failures lists the failed batches in order.
	Failures []BatchFailure
	// Written is the number of batches written.
	Written int
	// Total is the number of batches in the input.
	Total int
	// TotalRecords is the number of records in the input.
	TotalRecords int
	// NotSent is the number of batches after the last failure that were not sent.
	NotSent int
	// NotSentFirst and NotSentLast are the 1-based positions of the first and last
	// records not sent. Both are 0 when NotSent is 0.
	NotSentFirst int
	NotSentLast  int
}

func (e *BatchesError) Error() string {
	failed := make([]string, len(e.Failures))
	for i, failure := range e.Failures {
		failed[i] = fmt.Sprintf("batch %d (%d)", failure.Batch, failure.Code)
	}
	message := fmt.Sprintf("%d of %d batches written; failed: %s", e.Written, e.Total, strings.Join(failed, ", "))
	if e.NotSent > 0 {
		firstUnsentBatch := e.Failures[len(e.Failures)-1].Batch + 1
		batchRange := fmt.Sprintf("batches %d-%d", firstUnsentBatch, e.Total)
		if e.NotSent == 1 {
			batchRange = fmt.Sprintf("batch %d", firstUnsentBatch)
		}
		message += fmt.Sprintf("; not sent: %s (%s)", batchRange, recordRange(e.NotSentFirst, e.NotSentLast))
	}
	return message
}

// ExitError attaches an exit code to an error. The ingest command exits with it.
type ExitError struct {
	// Code is the process exit code.
	Code int
	// Err is the wrapped error.
	Err error
}

func (e *ExitError) Error() string { return e.Err.Error() }
func (e *ExitError) Unwrap() error { return e.Err }

// WithExit wraps err with an exit code.
func WithExit(code int, err error) error {
	return &ExitError{Code: code, Err: err}
}

// BatchOutcome values are the failed_outcome values printed by
// `databricks zerobus ingest --output json`.
type BatchOutcome string

const (
	// BatchNotSent means the batch never left the CLI: the token mint, the
	// client-side validation or the client setup refused it.
	BatchNotSent BatchOutcome = "not_sent"
	// BatchRejected means the server answered and refused the batch.
	BatchRejected BatchOutcome = "rejected"
	// BatchUnknown means the batch may or may not have been written.
	BatchUnknown BatchOutcome = "unknown"
)

// WriteProgress describes how far a failed ingest got. Records 1 to Written
// were written; the next Failed records are the failed batch; Total is the input size.
type WriteProgress struct {
	// Written is the number of records in the batches written before the failed batch.
	Written int
	// Failed is the number of records in the failed batch.
	Failed int
	// Total is the number of records in the input.
	Total int
	// Outcome says what happened to the failed batch.
	Outcome BatchOutcome
}

// WriteError is a failed ingest that carries its WriteProgress. The wrapped
// error keeps its message and, when the zerobus package chose one, its exit code.
type WriteError struct {
	Progress WriteProgress
	Err      error
}

func (e *WriteError) Error() string { return e.Err.Error() }
func (e *WriteError) Unwrap() error { return e.Err }

// ingestExitCode maps a failed batch to an exit code: from the token error, then
// from a deadline or an error the SDK retried, then from the gRPC status.
func ingestExitCode(err error) int {
	if tokenErr, ok := errors.AsType[*TokenError](err); ok {
		return tokenErr.exitCode()
	}
	if errors.Is(err, context.DeadlineExceeded) || sdk.Retryable(err) {
		return ExitUnavailable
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
	case ExitUnavailable:
		// Not "the service is down": the SDK also retries other errors, such as a
		// TLS error from a proxy, and they end here too.
		return "Check the table before you run the command again: a new run can write the records twice"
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

// IsEndpointUnreachable reports errors that can indicate a wrong Zerobus endpoint.
// Token errors refer to the workspace host, not the Zerobus endpoint.
func IsEndpointUnreachable(err error) bool {
	if _, ok := errors.AsType[*TokenError](err); ok {
		return false
	}
	if status.Code(err) == codes.Unavailable {
		return true
	}
	_, dns := errors.AsType[*net.DNSError](err)
	op, isOp := errors.AsType[*net.OpError](err)
	return dns || (isOp && op.Op == "dial")
}
