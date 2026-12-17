package zerobus

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"

	sdk "github.com/databricks/zerobus-sdk/purego/zerobus"
)

// maxBatchBytes is the SDK unary client's default payload limit. The CLI names
// it in the error message when the input is too large.
const maxBatchBytes = 10*1024*1024 - 64*1024

// IngestUnary writes all rows in one request with the SDK unary client.
// The SDK retries retryable errors, so a timeout can result in duplicate writes.
// insecureSkipVerify turns off TLS certificate checks for the Zerobus endpoint,
// as the profile's skip_verify does for the workspace host.
func IngestUnary(ctx context.Context, endpoint, workspaceURL string, tokens *TokenSource, rows []json.RawMessage, insecureSkipVerify bool) error {
	client, err := sdk.New(endpoint, workspaceURL, sdkOptions(insecureSkipVerify)...)
	if err != nil {
		return err
	}
	defer client.Close()
	unary, err := client.NewUnaryClientWithProvider(tokens.Table, tokens, sdk.WithUnaryJSON())
	if err != nil {
		return err
	}

	records := make([][]byte, len(rows))
	for i, row := range rows {
		records[i] = row
	}
	return writeRecords(ctx, unary, records)
}

func sdkOptions(insecureSkipVerify bool) []sdk.Option {
	if insecureSkipVerify {
		return []sdk.Option{sdk.WithTLSConfig(&tls.Config{InsecureSkipVerify: true})}
	}
	return nil
}

// recordsWriter lets tests replace the SDK unary client.
type recordsWriter interface {
	IngestRecords(ctx context.Context, records [][]byte) (*sdk.UnaryIngestResult, error)
}

// writeRecords sends all records in one IngestRecords call and turns a failure
// into an ExitError that says whether the records were written.
func writeRecords(ctx context.Context, unary recordsWriter, records [][]byte) error {
	// A nil error means the records are durable; the result has no fields yet.
	_, err := unary.IngestRecords(ctx, records)
	if err == nil {
		return nil
	}
	code := ingestExitCode(err)
	_, isTokenErr := errors.AsType[*TokenError](err)
	if validation, ok := errors.AsType[*sdk.ValidationError](err); ok {
		err = &validationInputError{message: validationMessage(validation, err, records), err: err}
		code = ExitInvalidInput
	} else if hint := serverHint(code); hint != "" && !isTokenErr {
		// A token error already says what to do, so it gets no second hint.
		err = WithHint(err, hint)
	}
	// Token errors and codes 13 to 15 mean the request was not written.
	if isTokenErr || code == ExitNotAuthorized || code == ExitTableNotFound || code == ExitInvalidInput {
		return WithExit(code, fmt.Errorf("no records written: %w", err))
	}
	return WithExit(code, fmt.Errorf("the request failed, so the records may or may not have been written: %w", err))
}

// validationInputError preserves the SDK cause without showing its zero-based record index.
type validationInputError struct {
	message string
	err     error
}

func (e *validationInputError) Error() string { return e.message }
func (e *validationInputError) Unwrap() error { return e.err }

func validationMessage(err *sdk.ValidationError, cause error, records [][]byte) string {
	var msg string
	switch err.Kind {
	case sdk.ValidationInvalidUTF8:
		msg = fmt.Sprintf("record %d is not valid UTF-8", err.RecordIndex+1)
	case sdk.ValidationNotJSONObject:
		msg = fmt.Sprintf("record %d is not a single JSON object", err.RecordIndex+1)
	case sdk.ValidationPayloadTooLarge:
		// The SDK checks the records joined into one JSON array but does not
		// export that size, so count the records, commas and brackets here.
		size := JSONArrayLen(records)
		if len(records) == 1 {
			msg = fmt.Sprintf("record 1 is %d bytes, over the Zerobus payload size limit of %d bytes, including JSON array brackets", size, maxBatchBytes)
		} else {
			// Splitting helps only when no single record is over the limit.
			return fmt.Sprintf("the input is %d bytes, over the Zerobus payload size limit of %d bytes, including JSON array brackets. Split the input into smaller runs and run again; a single record over the limit cannot be sent", size, maxBatchBytes)
		}
	default:
		msg = fmt.Sprintf("invalid input: %s", cause)
	}
	return msg + ". Fix the input and run again"
}
