package zerobus

import (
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
	rows := []json.RawMessage{json.RawMessage(`{"a":1}`), json.RawMessage(`{"a":2}`), json.RawMessage(`{"a":3}`)}
	// [{"a":1},{"a":2}] is 17 bytes, so a 17-byte limit fits two records per batch.
	batches := splitBatches(rows, 17)
	assert.Len(t, batches, 2)
	assert.Len(t, batches[0], 2)
	assert.Len(t, batches[1], 1)

	assert.Len(t, splitBatches(rows, 1000), 1)
	assert.Empty(t, splitBatches(nil, 1000))
}

// failingWriter fails the batch with index failAt and counts the batches it is given.
type failingWriter struct {
	failAt int
	err    error
	calls  int
}

func (w *failingWriter) IngestRecords(_ context.Context, _ [][]byte) (*sdk.UnaryIngestResult, error) {
	w.calls++
	if w.calls-1 == w.failAt {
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
			want:           "records 1-2 written; records 3-4 (batch 2 of 3) failed, so they may or may not have been written; record 5 was not sent: rpc error: code = Unavailable desc = down. Check the table before you run the command again: a new run can write the records twice. Records 1-2 are written: do not send them again",
		},
		{
			name:           "a failed last batch is a partial write",
			failAt:         2,
			err:            status.Error(codes.Unavailable, "down"),
			batchesWritten: 2,
			exitCode:       16,
			want:           "records 1-4 written; record 5 (batch 3 of 3) failed, so it may or may not have been written: rpc error: code = Unavailable desc = down. Check the table before you run the command again: a new run can write the records twice. Records 1-4 are written: do not send them again",
		},
		{
			name:           "a rejected second batch was not written",
			failAt:         1,
			err:            status.Error(codes.NotFound, "no table"),
			batchesWritten: 1,
			exitCode:       16,
			want:           "records 1-2 written; records 3-4 (batch 2 of 3) failed and were not written; record 5 was not sent: rpc error: code = NotFound desc = no table. Check the table name and run again. Records 1-2 are written: do not send them again",
		},
		{
			name:           "a token error on the second batch was not written",
			failAt:         1,
			err:            &TokenError{Source: "profile SERVICE_PRINCIPAL", Err: errors.New("no connection")},
			batchesWritten: 1,
			exitCode:       16,
			want:           "records 1-2 written; records 3-4 (batch 2 of 3) failed and were not written; record 5 was not sent: minting Zerobus token: no connection. Check the host in profile SERVICE_PRINCIPAL and run again. Records 1-2 are written: do not send them again",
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
			want:     "no records written (batch 1 of 3 failed): batch 1 of 3 exceeds the Zerobus payload size limit of 10420224 bytes. Fix the input and run again",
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
			want:     "no records written (batch 1 of 3 failed): batch 1 of 3 has invalid input: sdk: invalid input: ValidationKind(99). Fix the input and run again",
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
			want:           "records 1-2 written; records 3-4 (batch 2 of 3) failed and were not written; record 5 was not sent: record 4 is not valid UTF-8. Fix the input and run again. Records 1-2 are written: do not send them again",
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
			want:           "record 1 written; record 2 (batch 2 of 3) failed and was not written; records 3-5 were not sent: record 2 is not a single JSON object. Fix the input and run again. Record 1 is written: do not send it again",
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
			batchesWritten, err := writeBatches(t.Context(), w, input, 5)
			assert.Equal(t, tc.batchesWritten, batchesWritten)
			if tc.err == nil {
				require.NoError(t, err)
				assert.Equal(t, 3, w.calls)
				return
			}
			assert.EqualError(t, err, tc.want)
			assert.ErrorIs(t, err, tc.err)
			exitErr, ok := errors.AsType[*ExitError](err)
			require.True(t, ok)
			assert.Equal(t, tc.exitCode, exitErr.Code)
			assert.Equal(t, tc.failAt+1, w.calls)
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

	large := json.RawMessage(`{"x":"` + strings.Repeat("a", maxBatchBytes) + `"}`)
	_, err = IngestUnary(t.Context(), endpoint, server.URL, tokens, []json.RawMessage{large}, false)
	var exit *ExitError
	require.ErrorAs(t, err, &exit)
	assert.Equal(t, ExitInvalidInput, exit.Code)
	assert.Contains(t, err.Error(), "exceeds the Zerobus payload size limit")
	assert.Equal(t, 1, requests)
}
