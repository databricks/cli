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
// large as maxBatchBytes allows and sent one after another. Each batch is
// all-or-nothing, and the SDK retries retryable errors. It stops at the first
// failing batch and reports which rows were written. It returns the number of
// batches written. insecureSkipVerify turns off TLS certificate checks for the
// Zerobus endpoint, as the profile's skip_verify does for the workspace host.
func IngestUnary(ctx context.Context, endpoint, workspaceURL string, tokens *TokenSource, rows []json.RawMessage, insecureSkipVerify bool) (int, error) {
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

	return writeBatches(ctx, unary, batches)
}

// setupError marks a failure before any batch was sent: the first batch failed
// and the rest were not sent. Nothing reached the endpoint.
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

// writeBatches sends the batches one after another and stops at the first
// failing batch. It validates every record before sending any batch.
func writeBatches(ctx context.Context, unary recordsWriter, batches [][][]byte) (int, error) {
	total := 0
	for _, batch := range batches {
		total += len(batch)
	}
	record := 0
	for _, batch := range batches {
		for _, row := range batch {
			record++
			if len(row)+2 > maxBatchBytes {
				err := fmt.Errorf("no records written: record %d is %d bytes, over the Zerobus payload size limit of %d bytes, including JSON array brackets. Fix the input and run again", record, len(row)+2, maxBatchBytes)
				return 0, &WriteError{Progress: WriteProgress{Failed: len(batches[0]), Total: total, Outcome: BatchNotSent}, Err: WithExit(ExitInvalidInput, err)}
			}
			if !utf8.Valid(row) {
				err := fmt.Errorf("no records written: record %d is not valid UTF-8. Fix the input and run again", record)
				return 0, &WriteError{Progress: WriteProgress{Failed: len(batches[0]), Total: total, Outcome: BatchNotSent}, Err: WithExit(ExitInvalidInput, err)}
			}
		}
	}
	written := 0
	for i, batch := range batches {
		// The result has no fields yet; a nil error means the batch is durable.
		if _, err := unary.IngestRecords(ctx, batch); err != nil {
			code := ingestExitCode(err)
			_, isTokenErr := errors.AsType[*TokenError](err)
			// fix is the step that precedes a resend of a batch that was not written.
			fix := rejectionFix(code, isTokenErr)
			outcome := BatchUnknown
			if validation, ok := errors.AsType[*sdk.ValidationError](err); ok {
				// The SDK validates the body before it is sent, so the batch never left the CLI.
				outcome = BatchNotSent
				msg, validationFix := validationMessage(validation, err, written, len(batch))
				fix = validationFix
				if written == 0 && fix == cliErrorFix {
					msg += ". " + fix
				} else if written == 0 {
					msg += ". Fix the input and run again"
				}
				err = &validationInputError{
					message: msg,
					err:     err,
				}
				code = ExitInvalidInput
			} else {
				if isTokenErr {
					// A token error means no request reached the endpoint.
					outcome = BatchNotSent
				} else if code == ExitNotAuthorized || code == ExitTableNotFound || code == ExitInvalidInput {
					// Codes 13 to 15 are definite server rejections, so the batch was not written.
					outcome = BatchRejected
				}
				if hint := serverHint(code); written == 0 && hint != "" && !isTokenErr {
					// A token error already says what to do, so it gets no second hint.
					err = WithHint(err, hint)
				}
			}
			// Any other failure, such as an unavailable endpoint or a canceled
			// context, may have applied the batch before it failed.
			if written == 0 && outcome != BatchUnknown {
				progress := WriteProgress{Failed: len(batch), Total: total, Outcome: outcome}
				if len(batches) > 1 {
					return i, &WriteError{Progress: progress, Err: WithExit(code, fmt.Errorf("no records written (batch 1 of %d failed): %w", len(batches), err))}
				}
				return i, &WriteError{Progress: progress, Err: WithExit(code, fmt.Errorf("no records written: %w", err))}
			}
			if written > 0 {
				code = ExitPartiallyWritten
			}
			return i, partialWriteError(code, outcome, fix, written, len(batch), total, i+1, len(batches), err)
		}
		written += len(batch)
	}
	return len(batches), nil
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

// partialWriteError reports the records written, rejected or not sent. A
// rejected or not-sent batch was not written; any other failed batch has an
// unknown outcome. The next step depends on that outcome: fix the cause, or
// check the table first when the outcome is unknown. It carries the same outcome
// as typed progress, so the JSON error and the text cannot disagree.
func partialWriteError(exit int, outcome BatchOutcome, fix string, written, failed, total, batch, batches int, err error) error {
	end := written + failed
	msg := ""
	if written > 0 {
		msg = recordRange(1, written) + " written; "
	}
	msg += recordRange(written+1, end)
	if batches > 1 {
		msg += fmt.Sprintf(" (batch %d of %d)", batch, batches)
	}
	msg += " failed"
	if outcome != BatchUnknown {
		if failed == 1 {
			msg += " and was not written"
		} else {
			msg += " and were not written"
		}
	} else if failed == 1 {
		msg += ", so it may or may not have been written"
	} else {
		msg += ", so they may or may not have been written"
	}
	if end < total {
		msg += "; " + recordRange(end+1, total)
		if end+1 == total {
			msg += " was not sent"
		} else {
			msg += " were not sent"
		}
	}
	suffix := ""
	if written > 0 {
		resend := recordRange(written+1, total)
		switch {
		case outcome != BatchUnknown:
			suffix = ". " + fix + ", then send only " + resend + " again"
		case end == total:
			suffix = ". Check the table for " + resend + ", then send only " + resend + " if " + plural(failed, "it is", "they are") + " missing"
		default:
			failedRange := recordRange(written+1, end)
			suffix = ". Check the table for " + failedRange + ", then send only " + resend + ", or " + recordRange(end+1, total) + " if " + failedRange + " " + plural(failed, "was", "were") + " written"
		}
	}
	return &WriteError{
		Progress: WriteProgress{Written: written, Failed: failed, Total: total, Outcome: outcome},
		Err:      WithExit(exit, fmt.Errorf("%s: %w%s", msg, err, suffix)),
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
