package dresources

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEtagUpdateError(test *testing.T) {
	conflict := &apierr.APIError{StatusCode: http.StatusConflict, ErrorCode: "ABORTED", Message: "etag changed"}
	for _, testCase := range []struct {
		name       string
		err        error
		wantAdvice bool
	}{
		{
			name:       "etag conflict",
			err:        conflict,
			wantAdvice: true,
		},
		{
			name:       "wrapped etag conflict",
			err:        fmt.Errorf("update: %w", conflict),
			wantAdvice: true,
		},
		{
			name: "other conflict",
			err:  &apierr.APIError{StatusCode: http.StatusConflict, ErrorCode: "ALREADY_EXISTS"},
		},
		{
			name: "validation error",
			err:  &apierr.APIError{StatusCode: http.StatusBadRequest, ErrorCode: "ABORTED"},
		},
		{
			name: "transient error",
			err:  &apierr.APIError{StatusCode: http.StatusServiceUnavailable, ErrorCode: "UNAVAILABLE"},
		},
		{
			name: "non API error",
			err:  errors.New("read failed"),
		},
	} {
		test.Run(testCase.name, func(test *testing.T) {
			got := etagUpdateError(testCase.err)
			require.ErrorIs(test, got, testCase.err)
			if testCase.wantAdvice {
				assert.ErrorContains(test, got, "inspect the remote resource")
				assert.ErrorContains(test, got, "run 'bundle plan' to create a fresh plan")
				apiErr, ok := errors.AsType[*apierr.APIError](got)
				require.True(test, ok)
				assert.Same(test, conflict, apiErr)
			} else {
				assert.Same(test, testCase.err, got)
			}
		})
	}
}

func TestRemoteEtag(test *testing.T) {
	for _, testCase := range []struct {
		name      string
		state     any
		want      string
		wantError string
	}{
		{
			name:  "typed remote state",
			state: &resources.GenieAgentConfig{Etag: "etag-1"},
			want:  "etag-1",
		},
		{
			name:  "decoded map",
			state: map[string]any{"etag": "etag-2"},
			want:  "etag-2",
		},
		{
			name:      "missing",
			state:     map[string]any{},
			wantError: "could not read etag from remote state",
		},
		{
			name:      "nil",
			wantError: "could not read etag from remote state",
		},
		{
			name:      "typed nil",
			state:     (*resources.GenieAgentConfig)(nil),
			wantError: "could not read etag from remote state",
		},
		{
			name:      "typed state omits etag",
			state:     &resources.GenieAgentConfig{},
			wantError: "remote state etag is missing or empty",
		},
		{
			name:      "null etag",
			state:     map[string]any{"etag": nil},
			wantError: "remote state etag is missing or empty",
		},
		{
			name:      "empty",
			state:     map[string]any{"etag": ""},
			wantError: "remote state etag is missing or empty",
		},
		{
			name:      "number",
			state:     map[string]any{"etag": 42.0},
			wantError: "remote state etag must be a string, got float64",
		},
		{
			name:      "boolean",
			state:     map[string]any{"etag": true},
			wantError: "remote state etag must be a string, got bool",
		},
		{
			name:      "object",
			state:     map[string]any{"etag": map[string]any{}},
			wantError: "remote state etag must be a string, got map[string]interface {}",
		},
	} {
		test.Run(testCase.name, func(test *testing.T) {
			got, err := RemoteEtag(testCase.state)
			if testCase.wantError != "" {
				require.ErrorContains(test, err, testCase.wantError)
				assert.Empty(test, got)
				return
			}
			require.NoError(test, err)
			assert.Equal(test, testCase.want, got)
		})
	}
}

// recoveryTestContext keeps recoverEtagWrite's pauses and window short.
func recoveryTestContext(t *testing.T) context.Context {
	ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
	ctx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	t.Cleanup(cancel)
	return ctx
}

// recoveryRemote models a resource whose etag covers only "definition", like a Genie Agent.
func recoveryRemote(etag, definition, metadata string) map[string]any {
	return map[string]any{"etag": etag, "definition": definition, "metadata": metadata}
}

func TestRecoverEtagWrite(t *testing.T) {
	timeout := &apierr.APIError{StatusCode: http.StatusGatewayTimeout}
	for _, tc := range []struct {
		name      string
		updateErr error
		// The reads return these in order, then keep returning the last one.
		remotes   []map[string]any
		wantAdopt bool
		wantReads int
		// minReads replaces wantReads for recovery that only stops at its deadline.
		minReads int
	}{
		{
			name:      "applied write after timeout",
			updateErr: timeout,
			remotes:   []map[string]any{recoveryRemote("etag-2", "desired", "desired")},
			wantAdopt: true,
			wantReads: 1,
		},
		{
			name:      "conditional retry after applied write",
			updateErr: &apierr.APIError{StatusCode: http.StatusConflict, ErrorCode: "ABORTED"},
			remotes:   []map[string]any{recoveryRemote("etag-2", "desired", "desired")},
			wantAdopt: true,
			wantReads: 1,
		},
		{
			name:      "concurrent edit is not adopted",
			updateErr: timeout,
			remotes:   []map[string]any{recoveryRemote("etag-2", "concurrent", "desired")},
			wantReads: 1,
		},
		{
			name:      "matching payload with unchanged etag is adopted",
			updateErr: timeout,
			remotes:   []map[string]any{recoveryRemote("etag-1", "desired", "desired")},
			wantAdopt: true,
			wantReads: 1,
		},
		{
			name:      "write visible after an unchanged etag is adopted",
			updateErr: timeout,
			remotes: []map[string]any{
				recoveryRemote("etag-1", "stale", "stale"),
				recoveryRemote("etag-2", "desired", "desired"),
			},
			wantAdopt: true,
			wantReads: 2,
		},
		{
			name:      "unmatched payload with unchanged etag stops at the deadline",
			updateErr: timeout,
			remotes:   []map[string]any{recoveryRemote("etag-1", "stale", "stale")},
			minReads:  2,
		},
		{
			name:      "metadata visible after the definition is adopted",
			updateErr: timeout,
			remotes: []map[string]any{
				recoveryRemote("etag-2", "desired", "stale"),
				recoveryRemote("etag-2", "desired", "stale"),
				recoveryRemote("etag-2", "desired", "desired"),
			},
			wantAdopt: true,
			wantReads: 3,
		},
		{
			name:      "metadata that never matches stops at the deadline",
			updateErr: timeout,
			remotes:   []map[string]any{recoveryRemote("etag-2", "desired", "concurrent")},
			minReads:  2,
		},
		{
			name:      "concurrent definition edit while converging is not adopted",
			updateErr: timeout,
			remotes: []map[string]any{
				recoveryRemote("etag-2", "desired", "stale"),
				recoveryRemote("etag-3", "concurrent", "desired"),
			},
			wantReads: 2,
		},
		{
			name:      "permanent error is not read or adopted",
			updateErr: &apierr.APIError{StatusCode: http.StatusBadRequest},
			remotes:   []map[string]any{recoveryRemote("etag-2", "desired", "desired")},
		},
		{
			name:      "authorization error is not read or adopted",
			updateErr: &apierr.APIError{StatusCode: http.StatusForbidden},
			remotes:   []map[string]any{recoveryRemote("etag-2", "desired", "desired")},
		},
		{
			name:      "unclassified error is not read or adopted",
			updateErr: errors.New("stream error"),
			remotes:   []map[string]any{recoveryRemote("etag-2", "desired", "desired")},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reads := 0
			remote, adopted := recoverEtagWrite(recoveryTestContext(t), "etag-1", tc.updateErr, func(context.Context) (map[string]any, error) {
				remote := tc.remotes[min(reads, len(tc.remotes)-1)]
				reads++
				return remote, nil
			}, func(remote map[string]any) bool {
				return remote["definition"] == "desired" && remote["metadata"] == "desired"
			}, func(remote map[string]any) bool {
				return remote["definition"] == "desired"
			})
			if tc.minReads > 0 {
				require.GreaterOrEqual(t, reads, tc.minReads)
			} else {
				require.Equal(t, tc.wantReads, reads)
			}
			require.Equal(t, tc.wantAdopt, adopted)
			if adopted {
				require.Equal(t, tc.remotes[len(tc.remotes)-1], remote)
			} else {
				require.Empty(t, remote)
			}
		})
	}
}

func TestRecoverEtagWriteBoundsReadsWithoutCallerDeadline(t *testing.T) {
	start := time.Now()
	_, adopted := recoverEtagWrite(t.Context(), "etag-1", &apierr.APIError{StatusCode: http.StatusGatewayTimeout}, func(ctx context.Context) (map[string]any, error) {
		deadline, ok := ctx.Deadline()
		require.True(t, ok)
		assert.WithinDuration(t, start.Add(etagRecoveryTimeout), deadline, time.Second)
		return recoveryRemote("etag-2", "desired", "desired"), nil
	}, func(map[string]any) bool { return true }, func(map[string]any) bool { return true })
	require.True(t, adopted)
}

func TestRecoverEtagWriteStopsOnReadError(t *testing.T) {
	reads := 0
	_, adopted := recoverEtagWrite(recoveryTestContext(t), "etag-1", &apierr.APIError{StatusCode: http.StatusGatewayTimeout}, func(context.Context) (map[string]any, error) {
		reads++
		return nil, errors.New("read failed")
	}, func(map[string]any) bool { return true }, func(map[string]any) bool { return true })
	require.False(t, adopted)
	require.Equal(t, 1, reads)
}

func TestRecoverEtagWriteRejectsInvalidRemoteBeforeMatching(t *testing.T) {
	for _, tc := range []struct {
		name   string
		remote any
	}{
		{
			name:   "nil dashboard",
			remote: (*DashboardState)(nil),
		},
		{
			name:   "nil Genie Agent",
			remote: (*resources.GenieAgentConfig)(nil),
		},
		{
			name:   "empty etag",
			remote: &resources.GenieAgentConfig{},
		},
		{
			name:   "malformed etag",
			remote: map[string]any{"etag": 42},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			matched := false
			remote, adopted := recoverEtagWrite(recoveryTestContext(t), "etag-1", &apierr.APIError{StatusCode: http.StatusGatewayTimeout}, func(context.Context) (any, error) {
				return tc.remote, nil
			}, func(any) bool {
				matched = true
				return true
			}, func(any) bool {
				matched = true
				return true
			})
			require.False(t, adopted)
			require.Nil(t, remote)
			require.False(t, matched)
		})
	}
}

func TestRecoverEtagWriteReadsUntilFakeTimeout(t *testing.T) {
	for _, tc := range []struct {
		intervalMs string
		reads      int
	}{
		{intervalMs: "", reads: 20},    // twenty 500ms pauses use the 10s exactly
		{intervalMs: "2500", reads: 4}, // the fourth pause uses the rest exactly
		{intervalMs: "2400", reads: 5}, // four pauses fit, the fifth crosses the timeout
		{intervalMs: "3000", reads: 4}, // the fourth pause crosses it
	} {
		ctx := env.Set(t.Context(), retry.FakeClockVariable, "1")
		if tc.intervalMs != "" {
			ctx = env.Set(ctx, retry.IntervalMsVariable, tc.intervalMs)
		}
		// Ends the loop if the timeout doesn't count the fake pauses.
		ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		reads := 0
		remote, adopted := recoverEtagWrite(ctx, "etag-1", &apierr.APIError{StatusCode: http.StatusGatewayTimeout}, func(context.Context) (map[string]any, error) {
			reads++
			return recoveryRemote("etag-1", "old", "old"), nil
		}, func(map[string]any) bool { return false }, func(map[string]any) bool { return false })
		cancel()
		assert.False(t, adopted, "interval %q", tc.intervalMs)
		assert.Empty(t, remote, "interval %q", tc.intervalMs)
		assert.Equal(t, tc.reads, reads, "interval %q", tc.intervalMs)
	}
}
