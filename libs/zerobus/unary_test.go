package zerobus

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	sdk "github.com/databricks/zerobus-sdk/purego/zerobus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func discardRetry(string) {}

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

// failingWriter captures sent batches and can fail selected calls.
type failingWriter struct {
	attempts *attemptTracker
	retries  int
	failAt   int
	err      error
	errors   map[int]error
	cancelAt int
	cancel   context.CancelFunc
	calls    [][][]byte
}

func (w *failingWriter) IngestRecords(ctx context.Context, records [][]byte) (*sdk.UnaryIngestResult, error) {
	batch := make([][]byte, len(records))
	for i, record := range records {
		batch[i] = bytes.Clone(record)
	}
	w.calls = append(w.calls, batch)
	index := len(w.calls) - 1
	var err error
	if w.cancel != nil && ctx.Err() != nil {
		err = ctx.Err()
	} else if selected, ok := w.errors[index]; ok {
		err = selected
	} else if index == w.failAt {
		err = w.err
	}
	if err != nil {
		w.attempts.sent.Add(int32(w.retries))
		if _, token := errors.AsType[*TokenError](err); !token {
			w.attempts.sent.Add(1)
		}
		if code := status.Code(err); code == codes.Unauthenticated || code == codes.PermissionDenied {
			w.attempts.rejected.Add(1)
		}
		return nil, err
	}
	w.attempts.sent.Add(1)
	if index == w.cancelAt && w.cancel != nil {
		w.cancel()
	}
	return &sdk.UnaryIngestResult{}, nil
}

type retryingWriter struct {
	attempts *attemptTracker
	retryAt  []int
	failAt   int
	calls    int
}

func (w *retryingWriter) IngestRecords(ctx context.Context, _ [][]byte) (*sdk.UnaryIngestResult, error) {
	call := w.calls
	w.calls++
	if _, err := w.attempts.GetHeaders(ctx, w.attempts.Table); err != nil {
		return nil, err
	}
	if slices.Contains(w.retryAt, call) {
		if _, err := w.attempts.GetHeaders(ctx, w.attempts.Table); err != nil {
			return nil, err
		}
	}
	if call == w.failAt {
		return nil, status.Error(codes.Unavailable, "down")
	}
	return &sdk.UnaryIngestResult{}, nil
}

// newTestTracker returns a tracker whose TLS connection to the endpoint was made
// when connected is true.
func newTestTracker(connected bool) *attemptTracker {
	a := &attemptTracker{TokenSource: &TokenSource{Source: "profile SERVICE_PRINCIPAL", Host: "https://ws.test", Table: "c.s.t"}, logRetry: discardRetry}
	a.connected.Store(connected)
	return a
}

const testEndpoint = "https://1.zerobus.test"

func TestWriteBatchesCollectsFailures(t *testing.T) {
	batches := [][][]byte{{[]byte("1"), []byte("2")}, {[]byte("3"), []byte("4")}, {[]byte("5")}, {[]byte("6"), []byte("7")}, {[]byte("8")}}
	tests := []struct {
		name              string
		batches           [][][]byte
		errors            map[int]error
		cancelContext     bool
		wantWritten       int
		wantCode          int
		wantCalls         int
		wantFailures      []BatchFailure
		wantNotSent       int
		wantNotSentFirst  int
		wantNotSentLast   int
		wantErrorContains []string
		wantLineParts     [][]string
	}{
		{
			name: "mixed 15 and 17 after successful batches",
			errors: map[int]error{
				1: status.Error(codes.InvalidArgument, "bad record"),
				3: status.Error(codes.Unavailable, "service down"),
			},
			wantWritten:  3,
			wantCode:     ExitPartiallyWritten,
			wantCalls:    5,
			wantFailures: []BatchFailure{{Batch: 2, First: 3, Last: 4, Code: ExitInvalidInput, Outcome: BatchRejected}, {Batch: 4, First: 6, Last: 7, Code: ExitUnavailable, Outcome: BatchUnknown}},
			wantLineParts: [][]string{
				{"batch 2 of 5", "records 3-4", "bad record", "rejected", "Fix the input"},
				{"batch 4 of 5", "records 6-7", "Zerobus service stayed unavailable", "may or may not have been written", "Check the table"},
			},
			wantErrorContains: []string{"3 of 5 batches written", "failed: batch 2 (15), batch 4 (17)"},
		},
		{
			name: "mixed 15 and 17 with no successful batches",
			batches: [][][]byte{
				{[]byte("1")},
				{[]byte("2")},
			},
			errors: map[int]error{
				0: status.Error(codes.InvalidArgument, "bad record"),
				1: status.Error(codes.Unavailable, "service down"),
			},
			wantCode:          ExitPartiallyWritten,
			wantCalls:         2,
			wantFailures:      []BatchFailure{{Batch: 1, First: 1, Last: 1, Code: ExitInvalidInput, Outcome: BatchRejected}, {Batch: 2, First: 2, Last: 2, Code: ExitUnavailable, Outcome: BatchUnknown}},
			wantErrorContains: []string{"0 of 2 batches written", "failed: batch 1 (15), batch 2 (17)"},
		},
		{
			name: "all 15 failures with no successful batches",
			batches: [][][]byte{
				{[]byte("1")},
				{[]byte("2")},
				{[]byte("3")},
			},
			errors: map[int]error{
				0: status.Error(codes.InvalidArgument, "bad record 1"),
				1: status.Error(codes.InvalidArgument, "bad record 2"),
				2: status.Error(codes.InvalidArgument, "bad record 3"),
			},
			wantCode:          ExitInvalidInput,
			wantCalls:         3,
			wantFailures:      []BatchFailure{{Batch: 1, First: 1, Last: 1, Code: ExitInvalidInput, Outcome: BatchRejected}, {Batch: 2, First: 2, Last: 2, Code: ExitInvalidInput, Outcome: BatchRejected}, {Batch: 3, First: 3, Last: 3, Code: ExitInvalidInput, Outcome: BatchRejected}},
			wantErrorContains: []string{"0 of 3 batches written", "failed: batch 1 (15), batch 2 (15), batch 3 (15)"},
		},
		{
			name: "a token 17 then a service 17 stop before batch 3",
			batches: [][][]byte{
				{[]byte("1")},
				{[]byte("2")},
				{[]byte("3")},
			},
			errors: map[int]error{
				0: &TokenError{Source: "profile P", Err: errors.New("temporary failure")},
				1: status.Error(codes.Unavailable, "service down"),
				2: status.Error(codes.Unavailable, "service down"),
			},
			wantCode:          ExitUnavailable,
			wantCalls:         2,
			wantFailures:      []BatchFailure{{Batch: 1, First: 1, Last: 1, Code: ExitUnavailable, Outcome: BatchNotSent}, {Batch: 2, First: 2, Last: 2, Code: ExitUnavailable, Outcome: BatchUnknown}},
			wantNotSent:       1,
			wantNotSentFirst:  3,
			wantNotSentLast:   3,
			wantErrorContains: []string{"0 of 3 batches written", "failed: batch 1 (17), batch 2 (17)", "not sent: batch 3 (record 3)"},
			wantLineParts: [][]string{
				{"then send only record 1 again"},
				{"then send only records 2-3, or record 3 if record 2 was written"},
			},
		},
		{
			name: "two consecutive 17 failures stop before the third batch",
			errors: map[int]error{
				0: status.Error(codes.Unavailable, "service down"),
				1: status.Error(codes.Unavailable, "service down"),
			},
			wantCode:         ExitUnavailable,
			wantCalls:        2,
			wantFailures:     []BatchFailure{{Batch: 1, First: 1, Last: 2, Code: ExitUnavailable, Outcome: BatchUnknown}, {Batch: 2, First: 3, Last: 4, Code: ExitUnavailable, Outcome: BatchUnknown}},
			wantNotSent:      3,
			wantNotSentFirst: 5,
			wantNotSentLast:  8,
			wantLineParts: [][]string{
				{"then send only those again if missing"},
				{"then send only records 3-8, or records 5-8 if records 3-4 were written"},
			},
		},
		{
			name: "a successful batch resets consecutive 17 failures",
			errors: map[int]error{
				0: status.Error(codes.Unavailable, "service down"),
				2: status.Error(codes.Unavailable, "service down"),
			},
			wantWritten:  3,
			wantCode:     ExitPartiallyWritten,
			wantCalls:    5,
			wantFailures: []BatchFailure{{Batch: 1, First: 1, Last: 2, Code: ExitUnavailable, Outcome: BatchUnknown}, {Batch: 3, First: 5, Last: 5, Code: ExitUnavailable, Outcome: BatchUnknown}},
		},
		{
			name: "a 15 failure resets consecutive 17 failures",
			errors: map[int]error{
				0: status.Error(codes.Unavailable, "service down"),
				1: status.Error(codes.InvalidArgument, "bad record"),
				2: status.Error(codes.Unavailable, "service down"),
			},
			wantWritten:  2,
			wantCode:     ExitPartiallyWritten,
			wantCalls:    5,
			wantFailures: []BatchFailure{{Batch: 1, First: 1, Last: 2, Code: ExitUnavailable, Outcome: BatchUnknown}, {Batch: 2, First: 3, Last: 4, Code: ExitInvalidInput, Outcome: BatchRejected}, {Batch: 3, First: 5, Last: 5, Code: ExitUnavailable, Outcome: BatchUnknown}},
		},
		{
			name: "two consecutive 15 failures continue",
			errors: map[int]error{
				0: status.Error(codes.InvalidArgument, "bad record"),
				1: status.Error(codes.InvalidArgument, "bad record"),
			},
			wantWritten:  3,
			wantCode:     ExitPartiallyWritten,
			wantCalls:    5,
			wantFailures: []BatchFailure{{Batch: 1, First: 1, Last: 2, Code: ExitInvalidInput, Outcome: BatchRejected}, {Batch: 2, First: 3, Last: 4, Code: ExitInvalidInput, Outcome: BatchRejected}},
		},
		{
			name: "stop on exit 13 at batch 3",
			errors: map[int]error{
				2: status.Error(codes.PermissionDenied, "no grant"),
			},
			wantWritten:       2,
			wantCode:          ExitPartiallyWritten,
			wantCalls:         3,
			wantFailures:      []BatchFailure{{Batch: 3, First: 5, Last: 5, Code: ExitNotAuthorized, Outcome: BatchRejected}},
			wantNotSent:       2,
			wantNotSentFirst:  6,
			wantNotSentLast:   8,
			wantErrorContains: []string{"2 of 5 batches written", "failed: batch 3 (13)", "not sent: batches 4-5 (records 6-8)"},
			wantLineParts: [][]string{
				{"batch 3 of 5 (record 5) failed (exit 13): Zerobus denied the service principal in profile SERVICE_PRINCIPAL access to c.s.t (server message: \"no grant\"); rejected, so that record was not written. Check the table name, or ask the table owner to grant the service principal USE CATALOG, USE SCHEMA, SELECT and MODIFY, then send only records 5-8 again."},
			},
		},
		{
			name: "stop on exit 14",
			errors: map[int]error{
				0: status.Error(codes.NotFound, "missing table"),
			},
			wantCode:          ExitTableNotFound,
			wantCalls:         1,
			wantFailures:      []BatchFailure{{Batch: 1, First: 1, Last: 2, Code: ExitTableNotFound, Outcome: BatchRejected}},
			wantNotSent:       4,
			wantNotSentFirst:  3,
			wantNotSentLast:   8,
			wantErrorContains: []string{"0 of 5 batches written", "failed: batch 1 (14)", "not sent: batches 2-5 (records 3-8)"},
		},
		{
			name: "stop on unauthorized token at batch 2",
			errors: map[int]error{
				1: &TokenError{Source: "profile P", StatusCode: http.StatusUnauthorized},
			},
			wantWritten:       1,
			wantCode:          ExitPartiallyWritten,
			wantCalls:         2,
			wantFailures:      []BatchFailure{{Batch: 2, First: 3, Last: 4, Code: ExitCredentialsRejected, Outcome: BatchNotSent}},
			wantNotSent:       3,
			wantNotSentFirst:  5,
			wantNotSentLast:   8,
			wantErrorContains: []string{"1 of 5 batches written", "failed: batch 2 (12)", "not sent: batches 3-5 (records 5-8)"},
			wantLineParts:     [][]string{{"batch 2 of 5", "records 3-4", "exit 12", "rejected the client ID or secret in profile P", "Fix client_id and client_secret", "not sent, so those records were not written"}},
		},
		{
			name: "stop on forbidden token at batch 1",
			errors: map[int]error{
				0: &TokenError{Source: "profile P", Table: "main.default.events", StatusCode: http.StatusForbidden},
			},
			wantCode:          ExitNotAuthorized,
			wantCalls:         1,
			wantFailures:      []BatchFailure{{Batch: 1, First: 1, Last: 2, Code: ExitNotAuthorized, Outcome: BatchNotSent}},
			wantNotSent:       4,
			wantNotSentFirst:  3,
			wantNotSentLast:   8,
			wantErrorContains: []string{"0 of 5 batches written", "failed: batch 1 (13)", "not sent: batches 2-5 (records 3-8)"},
			wantLineParts:     [][]string{{"batch 1 of 5", "records 1-2", "exit 13", "may not write", "not sent, so those records were not written"}},
		},
		{
			name: "typed authorization failure after a written batch",
			errors: map[int]error{
				1: &TokenError{Source: "profile P", Table: "main.default.events", StatusCode: http.StatusForbidden},
			},
			wantWritten:       1,
			wantCode:          ExitPartiallyWritten,
			wantCalls:         2,
			wantFailures:      []BatchFailure{{Batch: 2, First: 3, Last: 4, Code: ExitNotAuthorized, Outcome: BatchNotSent}},
			wantNotSent:       3,
			wantNotSentFirst:  5,
			wantNotSentLast:   8,
			wantErrorContains: []string{"1 of 5 batches written", "failed: batch 2 (13)", "not sent: batches 3-5 (records 5-8)"},
			wantLineParts:     [][]string{{"batch 2 of 5", "records 3-4", "exit 13", "service principal in profile P may not write to main.default.events", "Check the table name", "not sent, so those records were not written"}},
		},
		{
			name: "stop on non-retryable token error",
			errors: map[int]error{
				0: &TokenError{Source: "profile P", StatusCode: http.StatusBadRequest},
			},
			wantCode:          1,
			wantCalls:         1,
			wantFailures:      []BatchFailure{{Batch: 1, First: 1, Last: 2, Code: 1, Outcome: BatchNotSent}},
			wantNotSent:       4,
			wantNotSentFirst:  3,
			wantNotSentLast:   8,
			wantErrorContains: []string{"0 of 5 batches written", "failed: batch 1 (1)", "not sent: batches 2-5 (records 3-8)"},
		},
		{
			name:          "stop on canceled context after one successful batch",
			cancelContext: true,
			wantWritten:   1,
			wantCode:      ExitInterrupted,
			wantCalls:     2,
			wantFailures: []BatchFailure{
				{Batch: 2, First: 3, Last: 4, Code: ExitInterrupted, Outcome: BatchUnknown},
			},
			wantNotSent:       3,
			wantNotSentFirst:  5,
			wantNotSentLast:   8,
			wantErrorContains: []string{"1 of 5 batches written", "failed: batch 2 (130)", "not sent: batches 3-5 (records 5-8)"},
		},
		{
			name: "SDK validation error after a failed batch",
			batches: [][][]byte{
				{[]byte("1"), []byte("2")},
				{[]byte("3"), []byte("4")},
			},
			errors: map[int]error{
				0: status.Error(codes.Unavailable, "down"),
				1: fmt.Errorf("sdk: %w", &sdk.ValidationError{Kind: sdk.ValidationNotJSONObject, RecordIndex: 1}),
			},
			wantCode:     ExitPartiallyWritten,
			wantCalls:    2,
			wantFailures: []BatchFailure{{Batch: 1, First: 1, Last: 2, Code: ExitUnavailable, Outcome: BatchUnknown}, {Batch: 2, First: 3, Last: 4, Code: ExitInvalidInput, Outcome: BatchNotSent}},
			wantLineParts: [][]string{
				{"batch 1 of 2"},
				{"batch 2 of 2", "record 4 is not a single JSON object", "Fix record 4"},
			},
		},
		{
			name: "SDK validation error in batch 2 after a written batch",
			errors: map[int]error{
				1: fmt.Errorf("sdk: %w", &sdk.ValidationError{Kind: sdk.ValidationNotJSONObject, RecordIndex: 1}),
			},
			wantWritten:  4,
			wantCode:     ExitPartiallyWritten,
			wantCalls:    5,
			wantFailures: []BatchFailure{{Batch: 2, First: 3, Last: 4, Code: ExitInvalidInput, Outcome: BatchNotSent}},
			wantLineParts: [][]string{
				{"batch 2 of 5 (records 3-4) failed (exit 15): record 4 is not a single JSON object; not sent, so those records were not written. Fix record 4, then send only records 3-4 again."},
			},
			wantErrorContains: []string{"4 of 5 batches written", "failed: batch 2 (15)"},
		},
		{
			name: "SDK payload too large in a multi-record batch after a written batch",
			errors: map[int]error{
				1: fmt.Errorf("sdk: %w", &sdk.ValidationError{Kind: sdk.ValidationPayloadTooLarge}),
			},
			wantWritten:  4,
			wantCode:     ExitPartiallyWritten,
			wantCalls:    5,
			wantFailures: []BatchFailure{{Batch: 2, First: 3, Last: 4, Code: ExitInvalidInput, Outcome: BatchNotSent}},
			wantLineParts: [][]string{
				{"batch 2 of 5 (records 3-4) failed (exit 15): the batch exceeds the Zerobus payload size limit of 10420224 bytes; not sent, so those records were not written. Report this CLI error, then send only records 3-4 again."},
			},
			wantErrorContains: []string{"4 of 5 batches written", "failed: batch 2 (15)"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			input := batches
			if tc.batches != nil {
				input = tc.batches
			}
			ctx := t.Context()
			attempts := newTestTracker(true)
			writer := &failingWriter{attempts: attempts, failAt: -1, errors: tc.errors, cancelAt: -1}
			if tc.cancelContext {
				ctx, writer.cancel = context.WithCancel(ctx)
				writer.cancelAt = 0
			}
			var lines []string
			written, _, err := writeBatches(ctx, writer, attempts, testEndpoint, input, func(line string) {
				lines = append(lines, line)
			})
			assert.Equal(t, tc.wantWritten, written)
			require.Error(t, err)
			exitErr, ok := errors.AsType[*ExitError](err)
			require.True(t, ok)
			assert.Equal(t, tc.wantCode, exitErr.Code)
			batchErr, ok := errors.AsType[*BatchesError](err)
			require.True(t, ok)
			assert.Equal(t, tc.wantWritten, batchErr.Written)
			assert.Equal(t, len(input), batchErr.Total)
			assert.Equal(t, tc.wantNotSent, batchErr.NotSent)
			assert.Equal(t, tc.wantNotSentFirst, batchErr.NotSentFirst)
			assert.Equal(t, tc.wantNotSentLast, batchErr.NotSentLast)
			assert.Len(t, batchErr.Failures, len(tc.wantFailures))
			assert.Len(t, writer.calls, tc.wantCalls)
			assert.Equal(t, input[:tc.wantCalls], writer.calls)
			for i, want := range tc.wantFailures {
				got := batchErr.Failures[i]
				assert.Equal(t, want.Batch, got.Batch)
				assert.Equal(t, want.First, got.First)
				assert.Equal(t, want.Last, got.Last)
				assert.Equal(t, want.Code, got.Code)
				assert.Equal(t, want.Outcome, got.Outcome)
				cause, _ := tc.errors[want.Batch-1]
				if want.Code == ExitInterrupted && cause == nil {
					cause = context.Canceled
				}
				require.Error(t, cause)
				assert.ErrorIs(t, got.Err, cause)
			}
			assert.Len(t, lines, len(tc.wantFailures))
			for i, line := range lines {
				assert.Equal(t, line, batchErr.Failures[i].Message)
			}
			for i, parts := range tc.wantLineParts {
				for _, part := range parts {
					assert.Contains(t, lines[i], part)
				}
			}
			for _, part := range tc.wantErrorContains {
				assert.Contains(t, err.Error(), part)
			}
		})
	}
}

func TestWriteBatchesUnavailableEndpointHint(t *testing.T) {
	for _, tc := range []struct {
		name     string
		errors   map[int]error
		wantHint []bool
	}{
		{
			name: "both batches unavailable",
			errors: map[int]error{
				0: status.Error(codes.Unavailable, "down"),
				1: status.Error(codes.Unavailable, "down"),
			},
			wantHint: []bool{true, true},
		},
		{
			name: "unavailable after a written batch",
			errors: map[int]error{
				1: status.Error(codes.Unavailable, "down"),
			},
			wantHint: []bool{false},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			attempts := newTestTracker(true)
			writer := &failingWriter{attempts: attempts, failAt: -1, errors: tc.errors}
			batches := [][][]byte{{[]byte("1"), []byte("2")}, {[]byte("3")}}
			var lines []string
			_, _, err := writeBatches(t.Context(), writer, attempts, testEndpoint, batches, func(line string) {
				lines = append(lines, line)
			})
			require.Error(t, err)
			require.Len(t, lines, len(tc.wantHint))
			for i, want := range tc.wantHint {
				if want {
					assert.Contains(t, lines[i], "If it persists, check zerobus_endpoint in profile SERVICE_PRINCIPAL")
				} else {
					assert.NotContains(t, lines[i], "If it persists, check zerobus_endpoint")
				}
			}
		})
	}
}

func TestWriteBatchesSingleBatchErrorUnchanged(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		rows [][]byte
		want string
	}{
		{
			name: "rejected batch",
			err:  status.Error(codes.NotFound, "no table"),
			want: `no records written: Zerobus reports that the table c.s.t doesn't exist (server message: "no table"). Check the table name, then run the command again`,
		},
		{
			name: "unknown outcome",
			err:  status.Error(codes.Unavailable, "down"),
			want: "record 1 failed, so it may or may not have been written: the Zerobus service stayed unavailable. Wait a few minutes. Check the table for record 1 before you run the command again: a new run can write it twice. If it persists, check zerobus_endpoint in profile SERVICE_PRINCIPAL",
		},
		{
			name: "unknown outcome for multiple records",
			err:  status.Error(codes.Unavailable, "down"),
			rows: [][]byte{[]byte("1"), []byte("2")},
			want: "records 1-2 failed, so they may or may not have been written: the Zerobus service stayed unavailable. Wait a few minutes. Check the table for records 1-2 before you run the command again: a new run can write them twice. If it persists, check zerobus_endpoint in profile SERVICE_PRINCIPAL",
		},
		{
			name: "SDK validation error",
			err:  fmt.Errorf("sdk: %w", &sdk.ValidationError{Kind: sdk.ValidationNotJSONObject}),
			want: "no records written: record 1 is not a single JSON object. Fix record 1, then run the command again",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			attempts := newTestTracker(true)
			writer := &failingWriter{attempts: attempts, failAt: 0, err: tc.err}
			rows := tc.rows
			if rows == nil {
				rows = [][]byte{[]byte("1")}
			}
			var lines []string
			written, _, err := writeBatches(t.Context(), writer, attempts, testEndpoint, [][][]byte{rows}, func(line string) {
				lines = append(lines, line)
			})
			assert.Zero(t, written)
			assert.EqualError(t, err, tc.want)
			assert.Empty(t, lines)
			assert.Len(t, writer.calls, 1)
		})
	}
}

func TestWriteBatchesReportsSuccessfulRetryRange(t *testing.T) {
	attempts := newTestTracker(true)
	attempts.token = "tok"
	var retryLines []string
	attempts.logRetry = func(line string) {
		retryLines = append(retryLines, line)
	}
	writer := &retryingWriter{attempts: attempts, retryAt: []int{0}, failAt: -1}

	count, maybeDuplicated, err := writeBatches(t.Context(), writer, attempts, testEndpoint, [][][]byte{{[]byte("1"), []byte("2")}}, func(string) {})
	require.NoError(t, err)
	assert.Equal(t, 1, count)
	assert.Equal(t, []DuplicateRange{{First: 1, Last: 2, Batch: 1}}, maybeDuplicated)
	assert.Equal(t, []string{"batch 1 of 1: attempt 2 of 5"}, retryLines)
}

func TestWriteBatchesRetryWithoutConnectionIsNotDuplicated(t *testing.T) {
	attempts := newTestTracker(false)
	attempts.token = "tok"
	writer := &retryingWriter{attempts: attempts, retryAt: []int{0}, failAt: -1}

	_, maybeDuplicated, err := writeBatches(t.Context(), writer, attempts, testEndpoint, [][][]byte{{[]byte("1")}}, func(string) {})
	require.NoError(t, err)
	assert.Empty(t, maybeDuplicated)
}

func TestWriteBatchesIncludesDuplicateRangesInFailure(t *testing.T) {
	attempts := newTestTracker(true)
	attempts.token = "tok"
	writer := &retryingWriter{attempts: attempts, retryAt: []int{1}, failAt: 2}
	batches := [][][]byte{{[]byte("1")}, {[]byte("2")}, {[]byte("3")}}

	_, _, err := writeBatches(t.Context(), writer, attempts, testEndpoint, batches, func(string) {})
	batchErr, ok := errors.AsType[*BatchesError](err)
	require.True(t, ok, "%v", err)
	assert.Equal(t, 2, batchErr.Written)
	assert.Equal(t, 3, batchErr.TotalRecords)
	assert.Equal(t, BatchUnknown, batchErr.Failures[0].Outcome)
	assert.Equal(t, []DuplicateRange{{First: 2, Last: 2, Batch: 2}}, batchErr.MaybeDuplicated)
}

func TestWriteBatchesKeepsDuplicateRangesOfAllRetriedBatches(t *testing.T) {
	// The retried batches have 2 and 3 records, so a range spans several records
	// and the second one starts after the first.
	batches := [][][]byte{{[]byte("1"), []byte("2")}, {[]byte("3"), []byte("4"), []byte("5")}, {[]byte("6")}}
	wantRanges := []DuplicateRange{
		{First: 1, Last: 2, Batch: 1},
		{First: 3, Last: 5, Batch: 2},
	}
	for _, tc := range []struct {
		name   string
		failAt int
	}{
		{
			name:   "all batches are written",
			failAt: -1,
		},
		{
			name:   "a later batch fails",
			failAt: 2,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			attempts := newTestTracker(true)
			attempts.token = "tok"
			writer := &retryingWriter{attempts: attempts, retryAt: []int{0, 1}, failAt: tc.failAt}

			_, maybeDuplicated, err := writeBatches(t.Context(), writer, attempts, testEndpoint, batches, func(string) {})
			if tc.failAt < 0 {
				require.NoError(t, err)
				assert.Equal(t, wantRanges, maybeDuplicated)
				return
			}
			batchErr, ok := errors.AsType[*BatchesError](err)
			require.True(t, ok, "%v", err)
			assert.Equal(t, wantRanges, batchErr.MaybeDuplicated)
		})
	}
}

func TestWriteBatchesReportsRetriesForFailedAndLaterBatches(t *testing.T) {
	batches := [][][]byte{{[]byte("1")}, {[]byte("2"), []byte("3")}, {[]byte("4")}}
	attempts := newTestTracker(true)
	attempts.token = "tok"
	var lines []string
	attempts.logRetry = func(line string) { lines = append(lines, line) }
	writer := &retryingWriter{attempts: attempts, retryAt: []int{0, 1, 2}, failAt: 1}
	var failureLines []string

	written, ranges, err := writeBatches(t.Context(), writer, attempts, testEndpoint, batches, func(line string) {
		failureLines = append(failureLines, line)
	})

	assert.Equal(t, 2, written)
	assert.Equal(t, []string{"batch 1 of 3: attempt 2 of 5", "batch 2 of 3: attempt 2 of 5", "batch 3 of 3: attempt 2 of 5"}, lines)
	wantRanges := []DuplicateRange{{First: 1, Last: 1, Batch: 1}, {First: 2, Last: 3, Batch: 2}, {First: 4, Last: 4, Batch: 3}}
	assert.Equal(t, wantRanges, ranges)
	batchErr, ok := errors.AsType[*BatchesError](err)
	require.True(t, ok, "%v", err)
	assert.Equal(t, wantRanges, batchErr.MaybeDuplicated)
	require.Len(t, batchErr.Failures, 1)
	assert.Equal(t, BatchUnknown, batchErr.Failures[0].Outcome)
	assert.Equal(t, []string{batchErr.Failures[0].Message}, failureLines)
}

func TestWriteBatchesInterrupted(t *testing.T) {
	batches := [][][]byte{{[]byte("1"), []byte("2")}, {[]byte("3"), []byte("4")}, {[]byte("5")}}
	for _, tc := range []struct {
		name         string
		failAt       int
		notConnected bool
		// err is the error of the interrupted batch; nil is a canceled gRPC call.
		err     error
		outcome BatchOutcome
		want    string
	}{
		{
			name:    "an interrupted second batch may have been written",
			failAt:  1,
			outcome: BatchUnknown,
			want:    "batch 2 of 3 (records 3-4) failed (exit 130): the command was interrupted; outcome unknown, so those records may or may not have been written. Check the table for records 3-4, then send only records 3-5, or record 5 if records 3-4 were written.",
		},
		{
			name:         "an interrupt before a connection sent nothing",
			notConnected: true,
			outcome:      BatchNotSent,
			want:         "batch 1 of 3 (records 1-2) failed (exit 130): the command was interrupted; not sent, so those records were not written. Send only records 1-5 again.",
		},
		{
			name:    "an interrupt after an auth rejection sent nothing",
			err:     status.Error(codes.Unauthenticated, "token expired"),
			outcome: BatchNotSent,
			want:    "batch 1 of 3 (records 1-2) failed (exit 130): the command was interrupted; not sent, so those records were not written. Send only records 1-5 again.",
		},
		{
			name:    "an interrupt while the second batch waits for its token sent nothing",
			failAt:  1,
			err:     &TokenError{Source: "profile SERVICE_PRINCIPAL", Host: "https://ws.test", Err: context.Canceled},
			outcome: BatchNotSent,
			want:    "batch 2 of 3 (records 3-4) failed (exit 130): the command was interrupted; not sent, so those records were not written. Send only records 3-5 again.",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			attempts := newTestTracker(!tc.notConnected)
			err := tc.err
			if err == nil {
				err = status.Error(codes.Canceled, "context canceled")
			}
			w := &failingWriter{attempts: attempts, failAt: tc.failAt, err: err}
			var lines []string
			_, _, err = writeBatches(ctx, w, attempts, testEndpoint, batches, func(line string) { lines = append(lines, line) })
			require.Equal(t, []string{tc.want}, lines)
			exitErr, ok := errors.AsType[*ExitError](err)
			require.True(t, ok)
			// An interrupt keeps its exit code, even after a written batch.
			assert.Equal(t, ExitInterrupted, exitErr.Code)
			batchErr, ok := errors.AsType[*BatchesError](err)
			require.True(t, ok)
			require.Len(t, batchErr.Failures, 1)
			assert.Equal(t, tc.outcome, batchErr.Failures[0].Outcome)
			assert.Equal(t, tc.want, batchErr.Failures[0].Message)
			assert.Equal(t, len(batches)-tc.failAt-1, batchErr.NotSent)
		})
	}
}

func TestAttemptTrackerEarlierAttemptSent(t *testing.T) {
	for _, tc := range []struct {
		name     string
		sent     int32
		rejected int32
		want     bool
	}{
		{
			name: "no attempt got headers",
		},
		{
			name: "an earlier attempt got headers",
			sent: 1,
			want: true,
		},
		{
			name:     "the only attempt with headers was rejected on auth",
			sent:     1,
			rejected: 1,
		},
		{
			name:     "a retry after an auth rejection got headers",
			sent:     2,
			rejected: 1,
			want:     true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newTestTracker(true)
			a.sent.Store(tc.sent)
			a.rejected.Store(tc.rejected)
			assert.Equal(t, tc.want, a.earlierAttemptSent())
		})
	}
}

func TestAttemptTrackerCountsHeadersAndRejections(t *testing.T) {
	a := newTestTracker(true)
	a.token = "tok"
	headers, err := a.GetHeaders(t.Context(), "c.s.t")
	require.NoError(t, err)
	assert.Equal(t, "Bearer tok", headers["authorization"])
	assert.Equal(t, int32(1), a.sent.Load())
	a.Invalidate(t.Context(), "c.s.t")
	assert.Equal(t, int32(1), a.rejected.Load())
	assert.Empty(t, a.token)
	a.startBatch(1)
	assert.Zero(t, a.sent.Load())
	assert.Zero(t, a.rejected.Load())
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
			want: fmt.Sprintf("no records written: record 3 is %d bytes, over the Zerobus payload size limit of %d bytes, including JSON array brackets. Fix record 3, then run the command again", len(large)+2, maxBatchBytes),
		},
		{
			name: "invalid UTF-8 in a later batch",
			row:  []byte{0xff},
			want: "no records written: record 3 is not valid UTF-8. Fix record 3, then run the command again",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			attempts := newTestTracker(false)
			w := &failingWriter{attempts: attempts, failAt: -1}
			batches := [][][]byte{{[]byte("{}"), []byte("{}")}, {tc.row}}
			count, _, err := writeBatches(t.Context(), w, attempts, testEndpoint, batches, func(string) {})
			assert.Zero(t, count)
			assert.EqualError(t, err, tc.want)
			exit, ok := errors.AsType[*ExitError](err)
			require.True(t, ok)
			assert.Equal(t, ExitInvalidInput, exit.Code)
			// No batch was sent, so all records are not sent.
			writeErr, ok := errors.AsType[*WriteError](err)
			require.True(t, ok)
			assert.Equal(t, WriteProgress{Total: 3}, writeErr.Progress)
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
			exitCode: ExitPartiallyWritten,
		},
		{
			name:     "a token error on the first batch was not sent",
			err:      &TokenError{Source: "profile SERVICE_PRINCIPAL", Host: "https://ws.test", Err: errors.New("no connection")},
			want:     WriteProgress{Failed: 2, Total: 5, Outcome: BatchNotSent},
			exitCode: ExitPartiallyWritten,
		},
		{
			name:     "an unavailable first batch has an unknown outcome",
			err:      status.Error(codes.Unavailable, "down"),
			want:     WriteProgress{Failed: 2, Total: 5, Outcome: BatchUnknown},
			exitCode: ExitPartiallyWritten,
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
			name:     "a pre-check failure in a later batch leaves every record not sent",
			batches:  [][][]byte{{[]byte("{}"), []byte("{}")}, {[]byte{0xff}}},
			want:     WriteProgress{Total: 3},
			exitCode: ExitInvalidInput,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := batches
			if tc.batches != nil {
				input = tc.batches
			}
			attempts := newTestTracker(true)
			w := &failingWriter{attempts: attempts, failAt: tc.failAt, err: tc.err}
			_, _, err := writeBatches(t.Context(), w, attempts, testEndpoint, input, func(string) {})
			require.Error(t, err)
			if len(input) == 1 || tc.err == nil {
				writeErr, ok := errors.AsType[*WriteError](err)
				require.True(t, ok, "%v", err)
				assert.Equal(t, tc.want, writeErr.Progress)
			} else {
				batchErr, ok := errors.AsType[*BatchesError](err)
				require.True(t, ok, "%v", err)
				require.Len(t, batchErr.Failures, 1)
				failure := batchErr.Failures[0]
				assert.Equal(t, tc.want.Written+1, failure.First)
				assert.Equal(t, tc.want.Written+tc.want.Failed, failure.Last)
				assert.Equal(t, tc.want.Outcome, failure.Outcome)
				assert.Equal(t, tc.want.Total, batchErr.TotalRecords)
			}
			// The exit code stays readable through the carrier.
			exitErr, ok := errors.AsType[*ExitError](err)
			require.True(t, ok)
			assert.Equal(t, tc.exitCode, exitErr.Code)
		})
	}
}

// TestIngestUnarySetupErrorsReportProgress checks that a client setup failure
// reports all records as not sent, without the SDK's message.
func TestIngestUnarySetupErrorsReportProgress(t *testing.T) {
	rows := []json.RawMessage{json.RawMessage(`{"id":1}`), json.RawMessage(`{"id":2}`)}
	for _, tc := range []struct {
		name     string
		endpoint string
		table    string
	}{
		{
			name:     "an SDK constructor failure reports every record as not sent",
			endpoint: "",
			table:    "main.default.events",
		},
		{
			name:     "a unary client constructor failure reports every record as not sent",
			endpoint: "https://1.zerobus.region.cloud.databricks.test",
			table:    "",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tokens := &TokenSource{Table: tc.table}
			_, _, err := IngestUnary(t.Context(), tc.endpoint, "https://workspace.test", tokens, rows, false, discardRetry, func(string) {})
			require.Error(t, err)
			writeErr, ok := errors.AsType[*WriteError](err)
			require.True(t, ok)
			assert.Equal(t, WriteProgress{Total: len(rows)}, writeErr.Progress)
			assert.EqualError(t, err, "no records written: the Zerobus client could not start. Run the command with --debug to see the error, and report it")
		})
	}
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

	_, _, err := IngestUnary(t.Context(), endpoint, server.URL, tokens, []json.RawMessage{[]byte(`{"id":1}`)}, false, discardRetry, func(string) {})
	var tokenErr *TokenError
	require.ErrorAs(t, err, &tokenErr)
	assert.Equal(t, http.StatusBadRequest, tokenErr.StatusCode)
	assert.Equal(t, 1, requests)
	// The single record is the failed batch 1, and nothing was sent.
	writeErr, ok := errors.AsType[*WriteError](err)
	require.True(t, ok)
	assert.Equal(t, WriteProgress{Failed: 1, Total: 1, Outcome: BatchNotSent}, writeErr.Progress)

	large := json.RawMessage(`{"x":"` + strings.Repeat("a", maxBatchBytes) + `"}`)
	_, _, err = IngestUnary(t.Context(), endpoint, server.URL, tokens, []json.RawMessage{large}, false, discardRetry, func(string) {})
	var exit *ExitError
	require.ErrorAs(t, err, &exit)
	assert.Equal(t, ExitInvalidInput, exit.Code)
	assert.EqualError(t, err, fmt.Sprintf("no records written: record 1 is %d bytes, over the Zerobus payload size limit of %d bytes, including JSON array brackets. Fix record 1, then run the command again", len(large)+2, maxBatchBytes))
	assert.Equal(t, 1, requests)

	atLimit := json.RawMessage(`{"x":"` + strings.Repeat("a", maxBatchBytes-10) + `"}`)
	require.Equal(t, maxBatchBytes, len(atLimit)+2)
	_, _, err = IngestUnary(t.Context(), endpoint, server.URL, tokens, []json.RawMessage{atLimit}, false, discardRetry, func(string) {})
	require.ErrorAs(t, err, &tokenErr)
	assert.Equal(t, 2, requests)
}
