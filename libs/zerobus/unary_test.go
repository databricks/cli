package zerobus

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	sdk "github.com/databricks/zerobus-sdk/purego/zerobus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestSplitBatchesFillUpToLimit(t *testing.T) {
	rows := []json.RawMessage{json.RawMessage(`{"a":1}`), json.RawMessage(`{"a":2}`), json.RawMessage(`{"a":3}`), json.RawMessage(`{"a":4}`), json.RawMessage(`{"a":5}`)}
	// [{"a":1},{"a":2}] is 17 bytes, so a 17-byte limit fits two records per batch.
	batches := splitBatches(rows, 17)
	require.Len(t, batches, 3)
	assert.Len(t, batches[0], 2)
	assert.Len(t, batches[1], 2)
	assert.Len(t, batches[2], 1)
	assert.Equal(t, [][][]byte{{rows[0], rows[1]}, {rows[2], rows[3]}, {rows[4]}}, batches)

	oversize := []json.RawMessage{[]byte(`{"a":1}`), []byte(`{"a":"1234567890"}`), []byte(`{"a":2}`)}
	assert.Equal(t, [][][]byte{{oversize[0]}, {oversize[1]}, {oversize[2]}}, splitBatches(oversize, 17))

	assert.Len(t, splitBatches(rows, 1000), 1)
	assert.Empty(t, splitBatches(nil, 1000))
}

// failingWriter fails the batch with index failAt and captures the batches it is given.
type failingWriter struct {
	failAt int
	err    error
	calls  [][][]byte
}

func (w *failingWriter) IngestRecords(_ context.Context, records [][]byte) (*sdk.UnaryIngestResult, error) {
	batch := make([][]byte, len(records))
	for i, record := range records {
		batch[i] = bytes.Clone(record)
	}
	w.calls = append(w.calls, batch)
	if len(w.calls)-1 == w.failAt {
		return nil, w.err
	}
	return &sdk.UnaryIngestResult{}, nil
}

func TestWriteBatchesStopsAtTheFirstFailure(t *testing.T) {
	batches := [][][]byte{{[]byte("1"), []byte("2")}, {[]byte("3"), []byte("4")}, {[]byte("5")}}
	for _, tc := range []struct {
		name           string
		failAt         int
		err            error
		batches        [][][]byte
		batchesWritten int
		exitCode       int
		want           string
	}{
		{
			name:     "a rejected first batch writes nothing",
			err:      status.Error(codes.NotFound, "no table"),
			exitCode: 14,
			want:     "no records written (batch 1 of 3 failed): rpc error: code = NotFound desc = no table. Check the table name and run again",
		},
		{
			name:     "a permission-denied first batch says what to grant",
			err:      status.Error(codes.PermissionDenied, "no grant"),
			exitCode: 13,
			want:     "no records written (batch 1 of 3 failed): rpc error: code = PermissionDenied desc = no grant. Check the table name, and ask the table owner to grant the service principal USE CATALOG, USE SCHEMA, SELECT and MODIFY",
		},
		{
			name:     "a server validation error says to fix the input",
			err:      status.Error(codes.InvalidArgument, "bad row"),
			exitCode: 15,
			want:     "no records written (batch 1 of 3 failed): rpc error: code = InvalidArgument desc = bad row. Fix the input and run again",
		},
		{
			name:     "an unavailable first batch has an unknown outcome",
			err:      status.Error(codes.Unavailable, "down"),
			exitCode: 17,
			want:     "records 1-2 (batch 1 of 3) failed, so they may or may not have been written; records 3-5 were not sent: rpc error: code = Unavailable desc = down. Check the table before you run the command again: a new run can write the records twice",
		},
		{
			name:     "a canceled first batch has an unknown outcome",
			err:      status.Error(codes.Canceled, "canceled"),
			exitCode: 17,
			want:     "records 1-2 (batch 1 of 3) failed, so they may or may not have been written; records 3-5 were not sent: rpc error: code = Canceled desc = canceled. Check the table before you run the command again: a new run can write the records twice",
		},
		{
			name:     "a plain canceled context has an unknown outcome",
			err:      context.Canceled,
			exitCode: 1,
			want:     "records 1-2 (batch 1 of 3) failed, so they may or may not have been written; records 3-5 were not sent: context canceled",
		},
		{
			name:     "a rejected single batch names no batch",
			batches:  [][][]byte{{[]byte("1")}},
			err:      status.Error(codes.NotFound, "no table"),
			exitCode: 14,
			want:     "no records written: rpc error: code = NotFound desc = no table. Check the table name and run again",
		},
		{
			name:     "an unavailable single batch names no batch",
			batches:  [][][]byte{{[]byte("1")}},
			err:      status.Error(codes.Unavailable, "down"),
			exitCode: 17,
			want:     "record 1 failed, so it may or may not have been written: rpc error: code = Unavailable desc = down. Check the table before you run the command again: a new run can write the records twice",
		},
		{
			name:     "a token error on the first batch writes nothing",
			err:      &TokenError{Source: "profile SERVICE_PRINCIPAL", Err: errors.New("no connection")},
			exitCode: 17,
			want:     "no records written (batch 1 of 3 failed): minting Zerobus token: no connection. Check the host in profile SERVICE_PRINCIPAL and run again",
		},
		{
			name:           "a failed second batch is a partial write",
			failAt:         1,
			err:            status.Error(codes.Unavailable, "down"),
			batchesWritten: 1,
			exitCode:       16,
			want:           "records 1-2 written; records 3-4 (batch 2 of 3) failed, so they may or may not have been written; record 5 was not sent: rpc error: code = Unavailable desc = down. Check the table for records 3-4, then send only records 3-5, or record 5 if records 3-4 were written",
		},
		{
			name:           "a failed one-record middle batch is a partial write",
			failAt:         1,
			batches:        [][][]byte{{[]byte("1")}, {[]byte("2")}, {[]byte("3")}},
			err:            status.Error(codes.Unavailable, "down"),
			batchesWritten: 1,
			exitCode:       16,
			want:           "record 1 written; record 2 (batch 2 of 3) failed, so it may or may not have been written; record 3 was not sent: rpc error: code = Unavailable desc = down. Check the table for record 2, then send only records 2-3, or record 3 if record 2 was written",
		},
		{
			name:           "a failed last batch is a partial write",
			failAt:         2,
			err:            status.Error(codes.Unavailable, "down"),
			batchesWritten: 2,
			exitCode:       16,
			want:           "records 1-4 written; record 5 (batch 3 of 3) failed, so it may or may not have been written: rpc error: code = Unavailable desc = down. Check the table for record 5, then send only record 5 if it is missing",
		},
		{
			name:           "a rejected second batch was not written",
			failAt:         1,
			err:            status.Error(codes.NotFound, "no table"),
			batchesWritten: 1,
			exitCode:       16,
			want:           "records 1-2 written; records 3-4 (batch 2 of 3) failed and were not written; record 5 was not sent: rpc error: code = NotFound desc = no table. Fix the table name, then send only records 3-5 again",
		},
		{
			name:           "a failed last batch of two records is a partial write",
			failAt:         2,
			batches:        [][][]byte{{[]byte("1")}, {[]byte("2")}, {[]byte("3"), []byte("4")}},
			err:            status.Error(codes.Unavailable, "down"),
			batchesWritten: 2,
			exitCode:       16,
			want:           "records 1-2 written; records 3-4 (batch 3 of 3) failed, so they may or may not have been written: rpc error: code = Unavailable desc = down. Check the table for records 3-4, then send only records 3-4 if they are missing",
		},
		{
			name:           "a permission-denied second batch says to fix the grants",
			failAt:         1,
			err:            status.Error(codes.PermissionDenied, "no grant"),
			batchesWritten: 1,
			exitCode:       16,
			want:           "records 1-2 written; records 3-4 (batch 2 of 3) failed and were not written; record 5 was not sent: rpc error: code = PermissionDenied desc = no grant. Fix the table grants, then send only records 3-5 again",
		},
		{
			name:           "an oversize second batch is a CLI error",
			failAt:         1,
			err:            fmt.Errorf("sdk: %w", &sdk.ValidationError{Kind: sdk.ValidationPayloadTooLarge, RecordIndex: 1}),
			batchesWritten: 1,
			exitCode:       16,
			want:           "records 1-2 written; records 3-4 (batch 2 of 3) failed and were not written; record 5 was not sent: batch exceeds the Zerobus payload size limit of 10420224 bytes. Report this CLI error, then send only records 3-5 again",
		},
		{
			name:           "a token error on the second batch was not written",
			failAt:         1,
			err:            &TokenError{Source: "profile SERVICE_PRINCIPAL", Err: errors.New("no connection")},
			batchesWritten: 1,
			exitCode:       16,
			want:           "records 1-2 written; records 3-4 (batch 2 of 3) failed and were not written; record 5 was not sent: minting Zerobus token: no connection. Check the host in profile SERVICE_PRINCIPAL and run again. Resolve the token error, then send only records 3-5 again",
		},
		// The SDK error wrapper has unexported fields, so wrap the validation cause here.
		{
			name: "oversize record",
			err: fmt.Errorf("sdk: %w", &sdk.ValidationError{
				Kind:        sdk.ValidationPayloadTooLarge,
				RecordIndex: 0,
			}),
			batches:  [][][]byte{{[]byte("1")}, {[]byte("2"), []byte("3")}, {[]byte("4"), []byte("5")}},
			exitCode: 15,
			want:     "no records written (batch 1 of 3 failed): record 1 exceeds the Zerobus payload size limit of 10420224 bytes, including JSON array brackets. Fix the input and run again",
		},
		{
			name: "oversize batch",
			err: fmt.Errorf("sdk: %w", &sdk.ValidationError{
				Kind:        sdk.ValidationPayloadTooLarge,
				RecordIndex: 1,
			}),
			exitCode: 15,
			want:     "no records written (batch 1 of 3 failed): batch exceeds the Zerobus payload size limit of 10420224 bytes. Report this CLI error",
		},
		{
			name: "invalid UTF-8",
			err: fmt.Errorf("sdk: %w", &sdk.ValidationError{
				Kind:        sdk.ValidationInvalidUTF8,
				RecordIndex: 1,
			}),
			exitCode: 15,
			want:     "no records written (batch 1 of 3 failed): record 2 is not valid UTF-8. Fix the input and run again",
		},
		{
			name: "not an object",
			err: fmt.Errorf("sdk: %w", &sdk.ValidationError{
				Kind:        sdk.ValidationNotJSONObject,
				RecordIndex: 1,
			}),
			exitCode: 15,
			want:     "no records written (batch 1 of 3 failed): record 2 is not a single JSON object. Fix the input and run again",
		},
		{
			name: "unknown validation kind",
			err: fmt.Errorf("sdk: %w", &sdk.ValidationError{
				Kind: 99,
			}),
			exitCode: 15,
			want:     "no records written (batch 1 of 3 failed): invalid input: sdk: invalid input: ValidationKind(99). Fix the input and run again",
		},
		{
			name:   "later validation failure",
			failAt: 1,
			err: fmt.Errorf("sdk: %w", &sdk.ValidationError{
				Kind:        sdk.ValidationInvalidUTF8,
				RecordIndex: 1,
			}),
			batchesWritten: 1,
			exitCode:       16,
			want:           "records 1-2 written; records 3-4 (batch 2 of 3) failed and were not written; record 5 was not sent: record 4 is not valid UTF-8. Fix record 4, then send only records 3-5 again",
		},
		{
			name:    "single written and rejected records",
			failAt:  1,
			batches: [][][]byte{{[]byte("1")}, {[]byte("2")}, {[]byte("3"), []byte("4"), []byte("5")}},
			err: fmt.Errorf("sdk: %w", &sdk.ValidationError{
				Kind: sdk.ValidationNotJSONObject,
			}),
			batchesWritten: 1,
			exitCode:       16,
			want:           "record 1 written; record 2 (batch 2 of 3) failed and was not written; records 3-5 were not sent: record 2 is not a single JSON object. Fix record 2, then send only records 2-5 again",
		},
		{
			name:           "all batches are written",
			failAt:         -1,
			batchesWritten: 3,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := &failingWriter{failAt: tc.failAt, err: tc.err}
			input := batches
			if tc.batches != nil {
				input = tc.batches
			}
			batchesWritten, err := writeBatches(t.Context(), w, input)
			assert.Equal(t, tc.batchesWritten, batchesWritten)
			if tc.err == nil {
				require.NoError(t, err)
				assert.Equal(t, input, w.calls)
				return
			}
			assert.EqualError(t, err, tc.want)
			assert.ErrorIs(t, err, tc.err)
			exitErr, ok := errors.AsType[*ExitError](err)
			require.True(t, ok)
			assert.Equal(t, tc.exitCode, exitErr.Code)
			assert.Equal(t, input[:tc.failAt+1], w.calls)
		})
	}
}

func TestWriteBatchesValidatesAllRecordsBeforeWriting(t *testing.T) {
	large := []byte(strings.Repeat("a", maxBatchBytes-1))
	for _, tc := range []struct {
		name string
		row  []byte
		want string
	}{
		{
			name: "oversize in a later batch",
			row:  large,
			want: fmt.Sprintf("no records written: record 3 is %d bytes, over the Zerobus payload size limit of %d bytes, including JSON array brackets. Fix the input and run again", len(large)+2, maxBatchBytes),
		},
		{
			name: "invalid UTF-8 in a later batch",
			row:  []byte{0xff},
			want: "no records written: record 3 is not valid UTF-8. Fix the input and run again",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := &failingWriter{failAt: -1}
			batches := [][][]byte{{[]byte("{}"), []byte("{}")}, {tc.row}}
			count, err := writeBatches(t.Context(), w, batches)
			assert.Zero(t, count)
			assert.EqualError(t, err, tc.want)
			exit, ok := errors.AsType[*ExitError](err)
			require.True(t, ok)
			assert.Equal(t, ExitInvalidInput, exit.Code)
			assert.Empty(t, w.calls)
		})
	}
}

// TestWriteBatchesReportsProgress checks the typed progress of a failed write,
// which the ingest command's JSON error reports as record ranges.
func TestWriteBatchesReportsProgress(t *testing.T) {
	batches := [][][]byte{{[]byte("1"), []byte("2")}, {[]byte("3"), []byte("4")}, {[]byte("5")}}
	for _, tc := range []struct {
		name     string
		failAt   int
		err      error
		batches  [][][]byte
		want     WriteProgress
		exitCode int
	}{
		{
			name:     "a rejected first batch was not written",
			err:      status.Error(codes.NotFound, "no table"),
			want:     WriteProgress{Failed: 2, Total: 5, Outcome: BatchRejected},
			exitCode: ExitTableNotFound,
		},
		{
			name:     "a client-side validation error was not sent",
			err:      fmt.Errorf("sdk: %w", &sdk.ValidationError{Kind: sdk.ValidationInvalidUTF8, RecordIndex: 1}),
			want:     WriteProgress{Failed: 2, Total: 5, Outcome: BatchNotSent},
			exitCode: ExitInvalidInput,
		},
		{
			name:     "a token error on the first batch was not sent",
			err:      &TokenError{Source: "profile SERVICE_PRINCIPAL", Err: errors.New("no connection")},
			want:     WriteProgress{Failed: 2, Total: 5, Outcome: BatchNotSent},
			exitCode: ExitUnavailable,
		},
		{
			name:     "an unavailable first batch has an unknown outcome",
			err:      status.Error(codes.Unavailable, "down"),
			want:     WriteProgress{Failed: 2, Total: 5, Outcome: BatchUnknown},
			exitCode: ExitUnavailable,
		},
		{
			name:     "a rejected second batch keeps the written count",
			failAt:   1,
			err:      status.Error(codes.NotFound, "no table"),
			want:     WriteProgress{Written: 2, Failed: 2, Total: 5, Outcome: BatchRejected},
			exitCode: ExitPartiallyWritten,
		},
		{
			name:     "an unavailable second batch has an unknown outcome",
			failAt:   1,
			err:      status.Error(codes.Unavailable, "down"),
			want:     WriteProgress{Written: 2, Failed: 2, Total: 5, Outcome: BatchUnknown},
			exitCode: ExitPartiallyWritten,
		},
		{
			name:     "a client-side validation error on the second batch was not sent",
			failAt:   1,
			err:      fmt.Errorf("sdk: %w", &sdk.ValidationError{Kind: sdk.ValidationInvalidUTF8, RecordIndex: 1}),
			want:     WriteProgress{Written: 2, Failed: 2, Total: 5, Outcome: BatchNotSent},
			exitCode: ExitPartiallyWritten,
		},
		{
			name:     "a rejected single batch holds all records",
			batches:  [][][]byte{{[]byte("1"), []byte("2"), []byte("3"), []byte("4"), []byte("5")}},
			err:      status.Error(codes.InvalidArgument, "bad row"),
			want:     WriteProgress{Failed: 5, Total: 5, Outcome: BatchRejected},
			exitCode: ExitInvalidInput,
		},
		{
			name:     "a pre-check failure leaves later records not sent",
			batches:  [][][]byte{{[]byte("{}"), []byte("{}")}, {[]byte{0xff}}},
			want:     WriteProgress{Failed: 2, Total: 3, Outcome: BatchNotSent},
			exitCode: ExitInvalidInput,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := batches
			if tc.batches != nil {
				input = tc.batches
			}
			w := &failingWriter{failAt: tc.failAt, err: tc.err}
			_, err := writeBatches(t.Context(), w, input)
			require.Error(t, err)
			writeErr, ok := errors.AsType[*WriteError](err)
			require.True(t, ok, "%v", err)
			assert.Equal(t, tc.want, writeErr.Progress)
			// The exit code stays readable through the carrier.
			exitErr, ok := errors.AsType[*ExitError](err)
			require.True(t, ok)
			assert.Equal(t, tc.exitCode, exitErr.Code)
		})
	}
}

// TestIngestUnarySetupErrorsReportProgress checks that a client setup failure
// reports the first batch as failed and not sent, so the JSON error names it.
func TestIngestUnarySetupErrorsReportProgress(t *testing.T) {
	rows := []json.RawMessage{json.RawMessage(`{"id":1}`), json.RawMessage(`{"id":2}`)}
	for _, tc := range []struct {
		name     string
		endpoint string
		table    string
	}{
		{
			name:     "an SDK constructor failure reports batch 1 as not sent",
			endpoint: "",
			table:    "main.default.events",
		},
		{
			name:     "a unary client constructor failure reports batch 1 as not sent",
			endpoint: "https://1.zerobus.region.cloud.databricks.test",
			table:    "",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tokens := &TokenSource{Table: tc.table}
			_, err := IngestUnary(t.Context(), tc.endpoint, "https://workspace.test", tokens, rows, false)
			require.Error(t, err)
			writeErr, ok := errors.AsType[*WriteError](err)
			require.True(t, ok)
			assert.Equal(t, WriteProgress{Failed: len(rows), Total: len(rows), Outcome: BatchNotSent}, writeErr.Progress)
		})
	}
}

func TestSDKOptions(t *testing.T) {
	assert.Empty(t, sdkOptions(false))
	assert.Len(t, sdkOptions(true), 1)
}

func TestIngestUnaryUsesTokenAndValidatesSize(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		assert.Equal(t, "/oidc/v1/token", r.URL.Path)
		http.Error(w, "invalid credentials", http.StatusBadRequest)
	}))
	defer server.Close()
	tokens := &TokenSource{Host: server.URL, WorkspaceID: "1", Table: "main.default.events", HTTPClient: server.Client()}
	endpoint := "https://1.zerobus.region.cloud.databricks.test"

	_, err := IngestUnary(t.Context(), endpoint, server.URL, tokens, []json.RawMessage{[]byte(`{"id":1}`)}, false)
	var tokenErr *TokenError
	require.ErrorAs(t, err, &tokenErr)
	assert.Equal(t, http.StatusBadRequest, tokenErr.StatusCode)
	assert.Equal(t, 1, requests)
	// The single record is the failed batch 1, and nothing was sent.
	writeErr, ok := errors.AsType[*WriteError](err)
	require.True(t, ok)
	assert.Equal(t, WriteProgress{Failed: 1, Total: 1, Outcome: BatchNotSent}, writeErr.Progress)

	large := json.RawMessage(`{"x":"` + strings.Repeat("a", maxBatchBytes) + `"}`)
	_, err = IngestUnary(t.Context(), endpoint, server.URL, tokens, []json.RawMessage{large}, false)
	var exit *ExitError
	require.ErrorAs(t, err, &exit)
	assert.Equal(t, ExitInvalidInput, exit.Code)
	assert.EqualError(t, err, fmt.Sprintf("no records written: record 1 is %d bytes, over the Zerobus payload size limit of %d bytes, including JSON array brackets. Fix the input and run again", len(large)+2, maxBatchBytes))
	assert.Equal(t, 1, requests)

	atLimit := json.RawMessage(`{"x":"` + strings.Repeat("a", maxBatchBytes-10) + `"}`)
	require.Equal(t, maxBatchBytes, len(atLimit)+2)
	_, err = IngestUnary(t.Context(), endpoint, server.URL, tokens, []json.RawMessage{atLimit}, false)
	require.ErrorAs(t, err, &tokenErr)
	assert.Equal(t, 2, requests)
}
