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

// maxBatchBytes is the SDK unary client's payload limit, just
// under the 10 MiB service limit. It counts the JSON array brackets and commas.
const maxBatchBytes = 10*1024*1024 - 64*1024

// IngestUnary writes rows with the SDK unary client, packed into batches as
// large as maxBatchBytes allows and sent one after another. Each batch is
// all-or-nothing, and the SDK retries retryable errors. It stops at the first
// failing batch and reports which rows were written. It returns the number of
// batches written. insecureSkipVerify turns off TLS certificate checks for the
// Zerobus endpoint, as the profile's skip_verify does for the workspace host.
func IngestUnary(ctx context.Context, endpoint, workspaceURL string, tokens *TokenSource, rows []json.RawMessage, insecureSkipVerify bool) (int, error) {
	client, err := sdk.New(endpoint, workspaceURL, sdkOptions(insecureSkipVerify)...)
	if err != nil {
		return 0, err
	}
	defer client.Close()
	unary, err := client.NewUnaryClientWithProvider(tokens.Table, tokens, sdk.WithUnaryJSON(), sdk.WithUnaryMaxPayloadBytes(maxBatchBytes))
	if err != nil {
		return 0, err
	}

	return writeBatches(ctx, unary, splitBatches(rows, maxBatchBytes))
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
		for _, row := range batch {
			total++
			if len(row)+2 > maxBatchBytes {
				return 0, WithExit(ExitInvalidInput, fmt.Errorf("no records written: record %d is %d bytes, over the Zerobus payload size limit of %d bytes, including JSON array brackets. Fix the input and run again", total, len(row)+2, maxBatchBytes))
			}
			if !utf8.Valid(row) {
				return 0, WithExit(ExitInvalidInput, fmt.Errorf("no records written: record %d is not valid UTF-8. Fix the input and run again", total))
			}
		}
	}
	written := 0
	for i, batch := range batches {
		// The result has no fields yet; a nil error means the batch is durable.
		if _, err := unary.IngestRecords(ctx, batch); err != nil {
			code := ingestExitCode(err)
			_, isTokenErr := errors.AsType[*TokenError](err)
			if validation, ok := errors.AsType[*sdk.ValidationError](err); ok {
				msg := validationMessage(validation, err, written, len(batch), i+1, len(batches))
				msg += ". Fix the input and run again"
				err = &validationInputError{
					message: msg,
					err:     err,
				}
				code = ExitInvalidInput
			} else if hint := serverHint(code); hint != "" && !isTokenErr {
				// A token error already says what to do, so it gets no second hint.
				err = WithHint(err, hint)
			}
			// A token error means no request reached the endpoint, and codes 13 to
			// 15 are definite rejections, so the batch was not written. Any other
			// failure, such as an unavailable endpoint or a canceled context, may
			// have applied the batch before it failed.
			rejected := isTokenErr || code == ExitNotAuthorized || code == ExitTableNotFound || code == ExitInvalidInput
			if written == 0 && rejected {
				return i, WithExit(code, fmt.Errorf("no records written (batch 1 of %d failed): %w", len(batches), err))
			}
			if written > 0 {
				code = ExitPartiallyWritten
			}
			return i, partialWriteError(code, rejected, written, len(batch), total, i+1, len(batches), err)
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

func validationMessage(err *sdk.ValidationError, cause error, written, count, batch, batches int) string {
	switch err.Kind {
	case sdk.ValidationInvalidUTF8:
		return fmt.Sprintf("record %d is not valid UTF-8", written+err.RecordIndex+1)
	case sdk.ValidationNotJSONObject:
		return fmt.Sprintf("record %d is not a single JSON object", written+err.RecordIndex+1)
	case sdk.ValidationPayloadTooLarge:
		if count == 1 {
			return fmt.Sprintf("record %d exceeds the Zerobus payload size limit of %d bytes, including JSON array brackets", written+1, maxBatchBytes)
		}
		return fmt.Sprintf("batch %d of %d exceeds the Zerobus payload size limit of %d bytes", batch, batches, maxBatchBytes)
	default:
		return fmt.Sprintf("batch %d of %d has invalid input: %s", batch, batches, cause)
	}
}

// partialWriteError reports the records written, rejected or not sent. A
// rejected batch was not written; any other failed batch has an unknown outcome.
func partialWriteError(exit int, rejected bool, written, failed, total, batch, batches int, err error) error {
	end := written + failed
	msg := ""
	if written > 0 {
		msg = recordRange(1, written) + " written; "
	}
	msg += fmt.Sprintf("%s (batch %d of %d) failed", recordRange(written+1, end), batch, batches)
	if rejected {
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
	// A user who re-runs the whole input would write these records twice.
	suffix := ""
	switch {
	case written == 1:
		suffix = ". Record 1 is written: do not send it again"
	case written > 1:
		suffix = fmt.Sprintf(". Records 1-%d are written: do not send them again", written)
	}
	return WithExit(exit, fmt.Errorf("%s: %w%s", msg, err, suffix))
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
