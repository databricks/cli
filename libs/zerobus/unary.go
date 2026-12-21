package zerobus

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"unicode/utf8"

	"github.com/databricks/cli/libs/log"
	sdk "github.com/databricks/zerobus-sdk/purego/zerobus"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// maxBatchBytes is the payload limit the CLI sets on the SDK unary client, just
// under the 10 MiB service limit. It counts the JSON array brackets and commas.
const maxBatchBytes = 10*1024*1024 - 64*1024

// IngestUnary writes rows with the SDK unary client, packed into batches as
// large as maxBatchBytes allows and sent one after another. It tries later batches
// after exit code 15 or one exit 17. It stops after two consecutive exit 17s
// or any other failure. Each batch is all-or-nothing, and SDK retries can
// result in duplicate writes. It returns the number of batches written.
// For multi-batch input, onBatchError reports each failed batch as it fails.
// insecureSkipVerify turns off TLS certificate checks for the Zerobus endpoint,
// as the profile's skip_verify does for the workspace host.
func IngestUnary(ctx context.Context, endpoint, workspaceURL string, tokens *TokenSource, rows []json.RawMessage, insecureSkipVerify bool, onBatchError func(string)) (int, error) {
	batches := splitBatches(rows, maxBatchBytes)
	attempts := &attemptTracker{TokenSource: tokens}
	client, err := sdk.New(endpoint, workspaceURL, sdk.WithTLSConfig(attempts.tlsConfig(insecureSkipVerify)))
	if err != nil {
		return 0, setupError(ctx, err, len(rows))
	}
	defer client.Close()
	defer tokens.deleteRejected(ctx)
	unary, err := client.NewUnaryClientWithProvider(tokens.Table, attempts, sdk.WithUnaryJSON(), sdk.WithUnaryMaxPayloadBytes(maxBatchBytes))
	if err != nil {
		return 0, setupError(ctx, err, len(rows))
	}

	return writeBatches(ctx, unary, attempts, endpoint, batches, onBatchError)
}

// setupError reports a client that could not be created. The CLI checks the
// endpoint and the table first, so this is not expected; the SDK's message is
// in the debug log.
func setupError(ctx context.Context, err error, total int) error {
	log.Debugf(ctx, "zerobus client setup: %v", err)
	return &WriteError{
		Progress: WriteProgress{Total: total},
		Err:      &messageError{message: "no records written: the Zerobus client could not start. Run the command with --debug to see the error, and report it", err: err},
	}
}

// attemptTracker is the SDK headers provider of one ingest. The SDK reports
// only the last attempt's error, so the tracker records what the earlier
// attempts of the current batch did: how many got headers and so went on to
// send the batch, and how many the server then rejected on auth. It also
// records whether a TLS connection to the endpoint was ever made: without one,
// no batch was sent.
type attemptTracker struct {
	*TokenSource
	connected atomic.Bool
	sent      atomic.Int32
	rejected  atomic.Int32
}

func (a *attemptTracker) GetHeaders(ctx context.Context, tableName string) (map[string]string, error) {
	headers, err := a.TokenSource.GetHeaders(ctx, tableName)
	if err == nil {
		a.sent.Add(1)
	}
	return headers, err
}

// Invalidate is called after the server rejects an attempt on auth, so that
// attempt did not write the batch.
func (a *attemptTracker) Invalidate(ctx context.Context, tableName string) {
	a.rejected.Add(1)
	a.TokenSource.Invalidate(ctx, tableName)
}

// tlsConfig is the SDK's default TLS configuration, plus a callback that marks
// a completed handshake.
func (a *attemptTracker) tlsConfig(insecureSkipVerify bool) *tls.Config {
	return &tls.Config{
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: insecureSkipVerify, //nolint:gosec // the user opted in via skip_verify
		VerifyConnection: func(tls.ConnectionState) error {
			a.connected.Store(true)
			return nil
		},
	}
}

func (a *attemptTracker) startBatch() {
	a.sent.Store(0)
	a.rejected.Store(0)
}

// earlierAttemptSent reports whether an attempt of the current batch got
// headers and was not rejected on auth, so it may have written the batch.
func (a *attemptTracker) earlierAttemptSent() bool {
	return a.sent.Load()-a.rejected.Load() > 0
}

// recordsWriter is the part of the SDK unary client that writeBatches uses, so
// tests can replace it.
type recordsWriter interface {
	IngestRecords(ctx context.Context, records [][]byte) (*sdk.UnaryIngestResult, error)
}

// writeBatches validates every record before sending any batch. It reports each
// failure through onBatchError. It stops after two consecutive exit 17s or a
// failure other than exit 15 or 17. It returns the number of batches written.
func writeBatches(ctx context.Context, unary recordsWriter, attempts *attemptTracker, endpoint string, batches [][][]byte, onBatchError func(string)) (int, error) {
	totalRecords := 0
	for _, batch := range batches {
		totalRecords += len(batch)
	}
	record := 0
	for _, batch := range batches {
		for _, row := range batch {
			record++
			if len(row)+2 > maxBatchBytes {
				err := fmt.Errorf("no records written: record %d is %d bytes, over the Zerobus payload size limit of %d bytes, including JSON array brackets. Fix record %d, then run the command again", record, len(row)+2, maxBatchBytes, record)
				return 0, &WriteError{Progress: WriteProgress{Total: totalRecords}, Err: WithExit(ExitInvalidInput, err)}
			}
			if !utf8.Valid(row) {
				err := fmt.Errorf("no records written: record %d is not valid UTF-8. Fix record %d, then run the command again", record, record)
				return 0, &WriteError{Progress: WriteProgress{Total: totalRecords}, Err: WithExit(ExitInvalidInput, err)}
			}
		}
	}

	var failures []BatchFailure
	writtenBatches, recordOffset, attemptedBatches, previousCode := 0, 0, 0, 0
	for i, batch := range batches {
		attempts.startBatch()
		attemptedBatches = i + 1
		firstRecord := recordOffset + 1
		lastRecord := recordOffset + len(batch)
		recordOffset += len(batch)
		// The result has no fields yet; a nil error means the batch is durable.
		if _, err := unary.IngestRecords(ctx, batch); err != nil {
			log.Debugf(ctx, "zerobus: batch %d of %d failed: %v", i+1, len(batches), err)
			f := describeFailure(ctx, err, attempts, endpoint, firstRecord-1, len(batch))
			if len(batches) == 1 {
				return 0, failureError(f, err, 0, len(batch), totalRecords, 1, 1)
			}
			if f.code == ExitInterrupted {
				// A stop can race with the batch in flight.
				f.outcome = BatchUnknown
			}
			failure := BatchFailure{
				Batch: i + 1, First: firstRecord, Last: lastRecord, Code: f.code,
				Outcome: f.outcome,
				Err:     &messageError{message: f.cause, err: err},
			}
			stop := stopsBatches(f.code, previousCode)
			failure.Message = formatBatchFailure(failure, len(batches), totalRecords, f, stop)
			failures = append(failures, failure)
			onBatchError(failure.Message)
			if stop {
				break
			}
			previousCode = f.code
			continue
		}
		previousCode = 0
		writtenBatches++
	}
	if len(failures) == 0 {
		return writtenBatches, nil
	}

	notSent := len(batches) - attemptedBatches
	notSentFirst, notSentLast := 0, 0
	if notSent > 0 {
		notSentFirst = failures[len(failures)-1].Last + 1
		notSentLast = totalRecords
	}
	exitCode := batchFailuresExitCode(failures, writtenBatches)
	batchErr := &BatchesError{
		Failures:     failures,
		Written:      writtenBatches,
		Total:        len(batches),
		TotalRecords: totalRecords,
		NotSent:      notSent,
		NotSentFirst: notSentFirst,
		NotSentLast:  notSentLast,
	}
	return writtenBatches, WithExit(exitCode, batchErr)
}

// stopsBatches reports whether a failure ends the run. Exit 15 continues;
// exit 17 continues only if the previous batch did not also fail with 17.
func stopsBatches(code, previousCode int) bool {
	return code != ExitInvalidInput && (code != ExitUnavailable || previousCode == ExitUnavailable)
}

// formatBatchFailure returns the line for a failed batch. A failure that stops the
// run leaves the later batches unsent, so the resend step names them too.
func formatBatchFailure(failure BatchFailure, totalBatches, totalRecords int, f batchFailure, stop bool) string {
	records := recordRange(failure.First, failure.Last)
	message := fmt.Sprintf("batch %d of %d (%s) failed (exit %d): %s", failure.Batch, totalBatches, records, failure.Code, f.cause)
	resend, unsent := records, ""
	if failure.Batch < totalBatches && stop {
		resend = recordRange(failure.First, totalRecords)
		unsent = recordRange(failure.Last+1, totalRecords)
	}
	if failure.Outcome == BatchNotSent || failure.Outcome == BatchRejected {
		outcome := "those records were not written"
		if failure.First == failure.Last {
			outcome = "that record was not written"
		}
		kind := string(failure.Outcome)
		if failure.Outcome == BatchNotSent {
			kind = "not sent"
		}
		message += "; " + kind + ", so " + outcome + ". "
		if f.fix != "" {
			message += capitalize(f.fix) + ", then send only " + resend + " again."
		} else {
			message += "Send only " + resend + " again."
		}
	} else {
		outcome := "those records may or may not have been written"
		if failure.First == failure.Last {
			outcome = "that record may or may not have been written"
		}
		message += "; outcome unknown, so " + outcome + ". "
		if f.fix != "" {
			message += capitalize(f.fix) + ". "
		}
		if unsent == "" {
			message += "Check the table for " + records + ", then send only those again if missing."
		} else {
			written := "were"
			if failure.First == failure.Last {
				written = "was"
			}
			message += "Check the table for " + records + ", then send only " + resend + ", or " + unsent + " if " + records + " " + written + " written."
		}
	}
	if f.note != "" {
		message += " " + f.note + "."
	}
	return message
}

func batchFailuresExitCode(failures []BatchFailure, written int) int {
	if failures[len(failures)-1].Code == ExitInterrupted {
		return ExitInterrupted
	}
	if written > 0 {
		return ExitPartiallyWritten
	}
	code := failures[0].Code
	for _, failure := range failures[1:] {
		if failure.Code != code {
			return ExitPartiallyWritten
		}
	}
	return code
}

// batchFailure is what the command reports about a failed batch. It is built
// only from typed errors; the SDK's message is in the debug log.
type batchFailure struct {
	// code is the exit code when no batch was written before this one.
	code    int
	outcome BatchOutcome
	// cause says what went wrong.
	cause string
	// fix is the step before the records are sent again, or empty.
	fix string
	// note is extra help after the next step, or empty.
	note string
}

// describeFailure reads a failed batch from the typed error and the attempts.
func describeFailure(ctx context.Context, err error, attempts *attemptTracker, endpoint string, written, count int) batchFailure {
	source, table := attempts.Source, attempts.Table
	validation, isValidation := errors.AsType[*sdk.ValidationError](err)
	tokenErr, isTokenErr := errors.AsType[*TokenError](err)
	var f batchFailure
	switch {
	case ctx.Err() != nil:
		// Only the stop signal handler cancels the command's context. An attempt
		// that got no headers, such as one that waited for its token, sent nothing,
		// and one that the server rejected on auth wrote nothing.
		outcome := BatchUnknown
		if !attempts.earlierAttemptSent() {
			outcome = BatchNotSent
		}
		f = batchFailure{code: ExitInterrupted, outcome: outcome, cause: "the command was interrupted"}
	case isValidation:
		// The SDK validates the body before it is sent, so the batch never left the CLI.
		cause, fix := validationMessage(validation, written, count)
		f = batchFailure{code: ExitInvalidInput, outcome: BatchNotSent, cause: cause, fix: fix}
	case isTokenErr:
		// A token error means no request of this attempt reached the endpoint.
		t := tokenErr.classify()
		f = batchFailure{code: t.code, outcome: BatchNotSent, cause: t.summary, fix: t.fix, note: t.note}
	case !attempts.connected.Load():
		f = batchFailure{
			code:    ExitUnavailable,
			outcome: BatchNotSent,
			cause:   "could not connect to the Zerobus endpoint " + endpoint,
			fix:     "check zerobus_endpoint in " + source + " and your network connection",
			note:    EndpointFormatHint() + ". Run the command with --debug to see the connection error",
		}
	default:
		f = describeStatus(err, source, table, endpoint)
		// A wrong endpoint behind a load balancer can complete TLS and answer
		// Unavailable; after a written batch, the endpoint is right.
		if written == 0 && grpcStatus(err).Code() == codes.Unavailable {
			f.note = "If it persists, check zerobus_endpoint in " + source
		}
	}
	if !attempts.connected.Load() {
		// Without a TLS connection, no attempt sent the batch.
		if f.outcome == BatchUnknown {
			f.outcome = BatchNotSent
		}
		return f
	}
	// The last attempt got no token, but the SDK retried an earlier attempt
	// that may have written the batch. A server rejection keeps its outcome: the
	// same body is rejected the same way, so an earlier attempt was rejected
	// too or not processed.
	if isTokenErr && attempts.earlierAttemptSent() {
		f.outcome = BatchUnknown
	}
	return f
}

// describeStatus reads the gRPC status of a batch that reached the endpoint. A
// server rejection quotes the server's message, which names the cause.
func describeStatus(err error, source, table, endpoint string) batchFailure {
	st := grpcStatus(err)
	switch st.Code() {
	case codes.InvalidArgument, codes.OutOfRange, codes.FailedPrecondition:
		return batchFailure{code: ExitInvalidInput, outcome: BatchRejected, cause: "the server rejected the records" + serverMessage(st), fix: "fix the input"}
	case codes.NotFound:
		return batchFailure{code: ExitTableNotFound, outcome: BatchRejected, cause: "Zerobus reports that the table " + table + " doesn't exist" + serverMessage(st), fix: "check the table name"}
	case codes.PermissionDenied, codes.Unauthenticated:
		return batchFailure{code: ExitNotAuthorized, outcome: BatchRejected, cause: fmt.Sprintf("Zerobus denied the service principal in %s access to %s", source, table) + serverMessage(st), fix: "check the table name, or " + tableGrantsHint}
	case codes.Unimplemented:
		return batchFailure{code: 1, outcome: BatchRejected, cause: "the endpoint " + endpoint + " doesn't serve Zerobus ingestion", fix: "check zerobus_endpoint in " + source, note: EndpointFormatHint()}
	case codes.ResourceExhausted:
		return batchFailure{code: ExitUnavailable, outcome: BatchUnknown, cause: "the Zerobus service kept throttling the requests", fix: "wait a few minutes"}
	case codes.DeadlineExceeded:
		return batchFailure{code: ExitUnavailable, outcome: BatchUnknown, cause: "the Zerobus service did not answer in time", fix: "wait a few minutes"}
	case codes.Unavailable:
		return batchFailure{code: ExitUnavailable, outcome: BatchUnknown, cause: "the Zerobus service stayed unavailable", fix: "wait a few minutes"}
	case codes.OK, codes.Canceled, codes.Unknown, codes.AlreadyExists, codes.Aborted, codes.Internal, codes.DataLoss:
		// The SDK's retry classification decides below.
	}
	if errors.Is(err, context.DeadlineExceeded) || sdk.Retryable(err) {
		cause := "the Zerobus service failed"
		if st.Code() != codes.Unknown {
			cause += " (" + st.Code().String() + ")"
		}
		return batchFailure{code: ExitUnavailable, outcome: BatchUnknown, cause: cause, fix: "wait a few minutes", note: debugNote}
	}
	return batchFailure{code: 1, outcome: BatchUnknown, cause: "the Zerobus client failed", note: debugNote}
}

// grpcStatus returns the gRPC status in err's chain. status.Convert would
// replace the server's message with the text of the whole wrapped error.
func grpcStatus(err error) *status.Status {
	if se, ok := errors.AsType[interface {
		error
		GRPCStatus() *status.Status
	}](err); ok {
		return se.GRPCStatus()
	}
	return status.New(codes.Unknown, "")
}

// debugNote points to the debug log, which has the SDK's error.
const debugNote = "Run the command with --debug to see the error"

// serverMessage quotes the message of a server rejection, shortened.
func serverMessage(st *status.Status) string {
	msg := strings.TrimSpace(st.Message())
	if msg == "" {
		return ""
	}
	return fmt.Sprintf(" (server message: %q)", truncate(msg, 300))
}

// messageError keeps the SDK's error in the chain, for errors.As and the exit
// code, but shows only the CLI's message.
type messageError struct {
	message string
	err     error
}

func (e *messageError) Error() string { return e.message }
func (e *messageError) Unwrap() error { return e.err }

// cliErrorFix is the next step for a batch that the CLI built too large. The
// splitting and the record pre-check make that a CLI bug, not an input problem.
const cliErrorFix = "report this CLI error"

// validationMessage describes a validation error of the SDK and returns the
// step that precedes a resend of the rejected records.
func validationMessage(err *sdk.ValidationError, written, count int) (string, string) {
	record := fmt.Sprintf("record %d", written+err.RecordIndex+1)
	switch err.Kind {
	case sdk.ValidationInvalidUTF8:
		return record + " is not valid UTF-8", "fix " + record
	case sdk.ValidationNotJSONObject:
		return record + " is not a single JSON object", "fix " + record
	case sdk.ValidationPayloadTooLarge:
		if count == 1 {
			record = fmt.Sprintf("record %d", written+1)
			return fmt.Sprintf("%s exceeds the Zerobus payload size limit of %d bytes, including JSON array brackets", record, maxBatchBytes), "fix " + record
		}
		return fmt.Sprintf("the batch exceeds the Zerobus payload size limit of %d bytes", maxBatchBytes), cliErrorFix
	default:
		return "the Zerobus client refused " + record + " before sending it", "fix the input"
	}
}

// failureError reports the records written, rejected or not sent, the cause,
// and the next step. A rejected or not-sent batch was not written; any other
// failed batch has an unknown outcome, so the next step is to check the table
// first. It carries the same outcome as typed progress, so the JSON error and
// the text cannot disagree.
func failureError(f batchFailure, err error, written, failed, total, batch, batches int) error {
	end := written + failed
	var msg string
	switch {
	case written == 0 && f.outcome != BatchUnknown && batches > 1:
		msg = fmt.Sprintf("no records written (batch 1 of %d failed)", batches)
	case written == 0 && f.outcome != BatchUnknown:
		msg = "no records written"
	default:
		if written > 0 {
			msg = recordRange(1, written) + " written; "
		}
		msg += recordRange(written+1, end)
		if batches > 1 {
			msg += fmt.Sprintf(" (batch %d of %d)", batch, batches)
		}
		msg += " failed"
		switch {
		case f.outcome != BatchUnknown:
			msg += " and " + plural(failed, "was", "were") + " not written"
		default:
			msg += ", so " + plural(failed, "it", "they") + " may or may not have been written"
		}
		if end < total {
			msg += "; " + recordRange(end+1, total) + " " + plural(total-end, "was", "were") + " not sent"
		}
	}
	msg += ": " + f.cause + ". "

	failedRange := recordRange(written+1, end)
	resend := recordRange(written+1, total)
	switch {
	case f.outcome != BatchUnknown && written == 0 && f.fix != "":
		msg += capitalize(f.fix) + ", then run the command again"
	case f.outcome != BatchUnknown && written == 0:
		msg += "Run the command again"
	case f.outcome != BatchUnknown && f.fix != "":
		msg += capitalize(f.fix) + ", then send only " + resend + " again"
	case f.outcome != BatchUnknown:
		msg += "Send only " + resend + " again"
	default:
		if f.fix != "" {
			msg += capitalize(f.fix) + ". "
		}
		switch {
		case written == 0 && end == total:
			msg += "Check the table for " + failedRange + " before you run the command again: a new run can write " + plural(failed, "it", "them") + " twice"
		case end == total:
			msg += "Check the table for " + failedRange + ", then send only " + resend + " if " + plural(failed, "it is", "they are") + " missing"
		default:
			msg += "Check the table for " + failedRange + ", then send only " + resend + ", or " + recordRange(end+1, total) + " if " + failedRange + " " + plural(failed, "was", "were") + " written"
		}
	}

	if f.note != "" {
		msg += ". " + f.note
	}

	code := f.code
	if written > 0 && code != ExitInterrupted {
		code = ExitPartiallyWritten
	}
	return &WriteError{
		Progress: WriteProgress{Written: written, Failed: failed, Total: total, Outcome: f.outcome},
		Err:      WithExit(code, &messageError{message: msg, err: err}),
	}
}

// plural returns one for a single record and many otherwise.
func plural(count int, one, many string) string {
	if count == 1 {
		return one
	}
	return many
}

func recordRange(start, end int) string {
	if start == end {
		return fmt.Sprintf("record %d", start)
	}
	return fmt.Sprintf("records %d-%d", start, end)
}

// splitBatches splits rows into batches whose JSON array body (records, commas and
// brackets) is at most maxBytes. An oversized record gets a batch of its own.
func splitBatches(rows []json.RawMessage, maxBytes int) [][][]byte {
	records := make([][]byte, len(rows))
	var out [][][]byte
	start := 0
	// The closing bracket is one byte, and each record adds its length plus one separator.
	size := 1
	for i, row := range rows {
		if i > start && size+len(row)+1 > maxBytes {
			out = append(out, records[start:i])
			start, size = i, 1
		}
		records[i] = row
		size += len(row) + 1
	}
	if start < len(records) {
		out = append(out, records[start:])
	}
	return out
}
