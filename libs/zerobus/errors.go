package zerobus

import (
	"fmt"
	"strings"
)

// Exit codes of `databricks zerobus ingest`, one per failure class, so a
// script or an agent can branch without parsing the message. The command help
// lists them, and cmd/zerobus/README.md says what each one means.
const (
	// ExitConfig is a configuration error; cmd/zerobus/README.md lists the cases.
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
	// ExitInvalidInput is invalid input, or a batch the server rejected, for its
	// records or because the table can't take Zerobus writes. A rejected batch was
	// not written, and the command tries later batches.
	ExitInvalidInput = 15
	// ExitPartiallyWritten means at least one batch was written and at least one failed
	// or was not sent, or failed batches had different exit codes and none was written.
	ExitPartiallyWritten = 16
	// ExitUnavailable is a service or token endpoint that stayed unavailable,
	// throttled or unreachable after retries. After two batches in a row fail with 17,
	// the command stops. The error reports the failed batch's outcome.
	ExitUnavailable = 17
	// ExitInterrupted is the exit code for Ctrl-C (128 + SIGINT) and for a
	// cancellation with no caught signal. SIGTERM and SIGHUP give 128 plus the
	// signal number, 143 and 129 (see process.InterruptError.ExitCode).
	// The failed batch may or may not have been written, unless it was not sent yet.
	ExitInterrupted = 130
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
	// Outcome says whether the batch was not sent, rejected, or may have been written.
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
	// MaybeDuplicated lists the batches that may have been written more than once.
	MaybeDuplicated []DuplicateRange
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

// BatchOutcome values are the error.batches outcome values printed by
// `databricks zerobus ingest --output json`.
type BatchOutcome string

const (
	// BatchNotSent means the batch never left the CLI, for example because of
	// validation, a token failure, an interruption or a failed connection.
	BatchNotSent BatchOutcome = "not_sent"
	// BatchRejected means the server answered and refused the batch.
	BatchRejected BatchOutcome = "rejected"
	// BatchUnknown means the batch may or may not have been written.
	BatchUnknown BatchOutcome = "unknown"
)

// DuplicateRange is a 1-based inclusive record range in a batch that may have
// been written more than once because the SDK retried it.
type DuplicateRange struct {
	First int // First record in the range.
	Last  int // Last record in the range.
	Batch int // 1-based batch number.
}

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
	// MaybeDuplicated holds the failed batch's range if it may have been written more than once.
	MaybeDuplicated []DuplicateRange
}

// WriteError is a failed ingest that carries its WriteProgress. The wrapped
// error keeps its message and, when the zerobus package chose one, its exit code.
type WriteError struct {
	Progress WriteProgress
	Err      error
}

func (e *WriteError) Error() string { return e.Err.Error() }
func (e *WriteError) Unwrap() error { return e.Err }
