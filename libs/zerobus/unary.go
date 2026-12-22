package zerobus

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"unicode/utf8"

	sdk "github.com/databricks/zerobus-sdk/purego/zerobus"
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
	client, err := sdk.New(endpoint, workspaceURL, sdkOptions(insecureSkipVerify)...)
	if err != nil {
		return 0, setupError(err, batches, len(rows))
	}
	defer client.Close()
	defer tokens.deleteRejected(ctx)
	unary, err := client.NewUnaryClientWithProvider(tokens.Table, tokens, sdk.WithUnaryJSON(), sdk.WithUnaryMaxPayloadBytes(maxBatchBytes))
	if err != nil {
		return 0, setupError(err, batches, len(rows))
	}

	return writeBatches(ctx, unary, batches, onBatchError)
}

// setupError marks a client setup failure before any batch was sent: the first
// batch failed and the rest were not sent. Nothing reached the endpoint.
func setupError(err error, batches [][][]byte, total int) error {
	return &WriteError{Progress: WriteProgress{Failed: len(batches[0]), Total: total, Outcome: BatchNotSent}, Err: err}
}

func sdkOptions(insecureSkipVerify bool) []sdk.Option {
	if insecureSkipVerify {
		return []sdk.Option{sdk.WithTLSConfig(&tls.Config{InsecureSkipVerify: true})}
	}
	return nil
}

// recordsWriter is the part of the SDK unary client that writeBatches uses, so
// tests can replace it.
type recordsWriter interface {
	IngestRecords(ctx context.Context, records [][]byte) (*sdk.UnaryIngestResult, error)
}

// writeBatches validates every record before sending any batch. It reports each
// failure through onBatchError. It stops after two consecutive exit 17s or a
// failure other than exit 15 or 17. It returns the number of batches written.
func writeBatches(ctx context.Context, unary recordsWriter, batches [][][]byte, onBatchError func(string)) (int, error) {
	totalRecords := 0
	for _, batch := range batches {
		totalRecords += len(batch)
	}
	record := 0
	for _, batch := range batches {
		for _, row := range batch {
			record++
			if len(row)+2 > maxBatchBytes {
				err := fmt.Errorf("no records written: record %d is %d bytes, over the Zerobus payload size limit of %d bytes, including JSON array brackets. Fix the input and run again", record, len(row)+2, maxBatchBytes)
				return 0, &WriteError{Progress: WriteProgress{Total: totalRecords}, Err: WithExit(ExitInvalidInput, err)}
			}
			if !utf8.Valid(row) {
				err := fmt.Errorf("no records written: record %d is not valid UTF-8. Fix the input and run again", record)
				return 0, &WriteError{Progress: WriteProgress{Total: totalRecords}, Err: WithExit(ExitInvalidInput, err)}
			}
		}
	}

	var failures []BatchFailure
	writtenBatches, recordOffset, attemptedBatches, previousCode := 0, 0, 0, 0
	for i, batch := range batches {
		attemptedBatches = i + 1
		firstRecord := recordOffset + 1
		lastRecord := recordOffset + len(batch)
		recordOffset += len(batch)
		// The result has no fields yet; a nil error means the batch is durable.
		if _, err := unary.IngestRecords(ctx, batch); err != nil {
			originalErr := err
			code := ingestExitCode(err)
			_, isTokenErr := errors.AsType[*TokenError](err)
			fix := rejectionFix(code, isTokenErr)
			outcome := BatchUnknown
			if validation, ok := errors.AsType[*sdk.ValidationError](err); ok {
				outcome = BatchNotSent
				message, validationFix := validationMessage(validation, originalErr, firstRecord-1, len(batch))
				fix = validationFix
				if len(batches) == 1 {
					if fix == cliErrorFix {
						message += ". " + fix
					} else {
						message += ". Fix the input and run again"
					}
				}
				err = &validationInputError{message: message, err: originalErr}
				code = ExitInvalidInput
			}
			if outcome != BatchNotSent {
				if isTokenErr {
					outcome = BatchNotSent
				} else if code == ExitNotAuthorized || code == ExitTableNotFound || code == ExitInvalidInput {
					// Codes 13 to 15 are definite server rejections, so the batch was not written.
					outcome = BatchRejected
				}
			}
			// Keep the original single-batch error text. It is the only report in
			// this case, so it includes the cause and its next step.
			if len(batches) == 1 {
				if _, ok := errors.AsType[*sdk.ValidationError](originalErr); !ok {
					if hint := serverHint(code); hint != "" && !isTokenErr {
						err = WithHint(originalErr, hint)
					}
				}
				if outcome != BatchUnknown {
					return 0, &WriteError{Progress: WriteProgress{Failed: len(batch), Total: totalRecords, Outcome: outcome}, Err: WithExit(code, fmt.Errorf("no records written: %w", err))}
				}
				return 0, &WriteError{Progress: WriteProgress{Failed: len(batch), Total: totalRecords, Outcome: outcome}, Err: WithExit(code, fmt.Errorf("the request failed, so the records may or may not have been written: %w", err))}
			}

			failure := BatchFailure{
				Batch:   i + 1,
				First:   firstRecord,
				Last:    lastRecord,
				Code:    code,
				Outcome: outcome,
				Err:     err,
			}
			stop := stopsBatches(code, previousCode)
			failure.Message = formatBatchFailure(failure, len(batches), totalRecords, fix, stop)
			failures = append(failures, failure)
			onBatchError(failure.Message)
			if stop {
				break
			}
			previousCode = code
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
func formatBatchFailure(failure BatchFailure, totalBatches, totalRecords int, fix string, stop bool) string {
	records := recordRange(failure.First, failure.Last)
	message := fmt.Sprintf("batch %d of %d (%s) failed (exit %d): %v", failure.Batch, totalBatches, records, failure.Code, failure.Err)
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
		return fmt.Sprintf("%s; %s, so %s. %s, then send only %s again.", message, kind, outcome, fix, resend)
	}
	outcome := "those records may or may not have been written"
	if failure.First == failure.Last {
		outcome = "that record may or may not have been written"
	}
	if unsent == "" {
		return fmt.Sprintf("%s; outcome unknown, so %s. Check the table for %s, then send only those again if missing.", message, outcome, records)
	}
	written := "were"
	if failure.First == failure.Last {
		written = "was"
	}
	return fmt.Sprintf("%s; outcome unknown, so %s. Check the table for %s, then send only %s, or %s if %s %s written.", message, outcome, records, resend, unsent, records, written)
}

func batchFailuresExitCode(failures []BatchFailure, written int) int {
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

// validationInputError preserves the SDK cause without showing its batch-relative record index.
type validationInputError struct {
	message string
	err     error
}

func (e *validationInputError) Error() string { return e.message }
func (e *validationInputError) Unwrap() error { return e.err }

// cliErrorFix is the next step for a batch that the CLI built too large. The
// splitting and the record pre-check make that a CLI bug, not an input problem.
const cliErrorFix = "Report this CLI error"

// validationMessage describes a validation error of the SDK and returns the
// step that precedes a resend of the rejected records.
func validationMessage(err *sdk.ValidationError, cause error, written, count int) (string, string) {
	record := fmt.Sprintf("record %d", written+err.RecordIndex+1)
	switch err.Kind {
	case sdk.ValidationInvalidUTF8:
		return record + " is not valid UTF-8", "Fix " + record
	case sdk.ValidationNotJSONObject:
		return record + " is not a single JSON object", "Fix " + record
	case sdk.ValidationPayloadTooLarge:
		if count == 1 {
			record = fmt.Sprintf("record %d", written+1)
			return fmt.Sprintf("%s exceeds the Zerobus payload size limit of %d bytes, including JSON array brackets", record, maxBatchBytes), "Fix " + record
		}
		return fmt.Sprintf("batch exceeds the Zerobus payload size limit of %d bytes", maxBatchBytes), cliErrorFix
	default:
		return fmt.Sprintf("invalid input: %s", cause), "Fix the input"
	}
}

// rejectionFix returns the step before a resend for a batch that the server
// rejected with a gRPC error, or for a token error.
func rejectionFix(code int, isTokenErr bool) string {
	switch {
	case isTokenErr:
		return "Resolve the token error"
	case code == ExitNotAuthorized:
		return "Fix the table grants"
	case code == ExitTableNotFound:
		return "Fix the table name"
	}
	return "Fix the input"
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
