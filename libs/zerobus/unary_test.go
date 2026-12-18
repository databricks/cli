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

// failingWriter records the call and returns err.
type failingWriter struct {
	err     error
	calls   int
	records [][]byte
}

func (w *failingWriter) IngestRecords(_ context.Context, records [][]byte) (*sdk.UnaryIngestResult, error) {
	w.calls++
	w.records = records
	if w.err != nil {
		return nil, w.err
	}
	return &sdk.UnaryIngestResult{}, nil
}

func TestWriteRecords(t *testing.T) {
	records := [][]byte{[]byte("1"), []byte("2"), []byte("3")}
	for _, tc := range []struct {
		name     string
		err      error
		records  [][]byte
		exitCode int
		want     string
	}{
		{
			name:     "not found",
			err:      status.Error(codes.NotFound, "no table"),
			exitCode: 14,
			want:     "no records written: rpc error: code = NotFound desc = no table. Check the table name and run again",
		},
		{
			name:     "permission denied",
			err:      status.Error(codes.PermissionDenied, "no grant"),
			exitCode: 13,
			want:     "no records written: rpc error: code = PermissionDenied desc = no grant. Check the table name, and ask the table owner to grant the service principal USE CATALOG, USE SCHEMA, SELECT and MODIFY",
		},
		{
			name:     "server validation",
			err:      status.Error(codes.InvalidArgument, "bad row"),
			exitCode: 15,
			want:     "no records written: rpc error: code = InvalidArgument desc = bad row. Fix the input and run again",
		},
		{
			name:     "unavailable",
			err:      status.Error(codes.Unavailable, "down"),
			exitCode: 17,
			want:     "the request failed, so the records may or may not have been written: rpc error: code = Unavailable desc = down. Check the table before you run the command again: a new run can write the records twice",
		},
		{
			name:     "canceled context",
			err:      context.Canceled,
			exitCode: 1,
			want:     "the request failed, so the records may or may not have been written: context canceled",
		},
		{
			name:     "token error",
			err:      &TokenError{Source: "profile SERVICE_PRINCIPAL", Err: errors.New("no connection")},
			exitCode: 17,
			want:     "no records written: minting Zerobus token: no connection. Check the host in profile SERVICE_PRINCIPAL and run again",
		},
		// The SDK error wrapper has unexported fields, so wrap the validation cause here.
		{
			name:     "oversize record",
			err:      fmt.Errorf("sdk: %w", &sdk.ValidationError{Kind: sdk.ValidationPayloadTooLarge, RecordIndex: 0}),
			records:  [][]byte{[]byte("1")},
			exitCode: 15,
			want:     "no records written: record 1 is 3 bytes, over the Zerobus payload size limit of 10420224 bytes, including JSON array brackets. Fix the input and run again",
		},
		{
			name:     "oversize input",
			err:      fmt.Errorf("sdk: %w", &sdk.ValidationError{Kind: sdk.ValidationPayloadTooLarge, RecordIndex: 2}),
			exitCode: 15,
			want:     "no records written: the input is 7 bytes, over the Zerobus payload size limit of 10420224 bytes, including JSON array brackets. Split the input into smaller runs and run again; a single record over the limit cannot be sent",
		},
		{
			name:     "invalid UTF-8",
			err:      fmt.Errorf("sdk: %w", &sdk.ValidationError{Kind: sdk.ValidationInvalidUTF8, RecordIndex: 1}),
			exitCode: 15,
			want:     "no records written: record 2 is not valid UTF-8. Fix the input and run again",
		},
		{
			name:     "not an object",
			err:      fmt.Errorf("sdk: %w", &sdk.ValidationError{Kind: sdk.ValidationNotJSONObject, RecordIndex: 1}),
			exitCode: 15,
			want:     "no records written: record 2 is not a single JSON object. Fix the input and run again",
		},
		{
			name:     "unknown validation kind",
			err:      fmt.Errorf("sdk: %w", &sdk.ValidationError{Kind: 99}),
			exitCode: 15,
			want:     "no records written: invalid input: sdk: invalid input: ValidationKind(99). Fix the input and run again",
		},
		{
			name: "success",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := &failingWriter{err: tc.err}
			input := records
			if tc.records != nil {
				input = tc.records
			}
			err := writeRecords(t.Context(), w, input)
			assert.Equal(t, 1, w.calls)
			assert.Equal(t, input, w.records)
			if tc.err == nil {
				require.NoError(t, err)
				return
			}
			assert.EqualError(t, err, tc.want)
			assert.ErrorIs(t, err, tc.err)
			exitErr, ok := errors.AsType[*ExitError](err)
			require.True(t, ok)
			assert.Equal(t, tc.exitCode, exitErr.Code)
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

	err := IngestUnary(t.Context(), endpoint, server.URL, tokens, []json.RawMessage{[]byte(`{"id":1}`)}, false)
	var tokenErr *TokenError
	require.ErrorAs(t, err, &tokenErr)
	assert.Equal(t, http.StatusBadRequest, tokenErr.StatusCode)
	assert.Equal(t, 1, requests)

	large := json.RawMessage(`{"x":"` + strings.Repeat("a", maxBatchBytes) + `"}`)
	err = IngestUnary(t.Context(), endpoint, server.URL, tokens, []json.RawMessage{large}, false)
	var exit *ExitError
	require.ErrorAs(t, err, &exit)
	assert.Equal(t, ExitInvalidInput, exit.Code)
	assert.Contains(t, err.Error(), "over the Zerobus payload size limit")
	assert.Equal(t, 1, requests)
}
