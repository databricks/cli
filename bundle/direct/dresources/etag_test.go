package dresources

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/databricks/cli/bundle/config/resources"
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

func TestRemoteEtag(t *testing.T) {
	for _, tc := range []struct {
		name  string
		state any
		want  string
		fail  bool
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
			name:  "missing",
			state: map[string]any{},
			fail:  true,
		},
		{
			name: "nil",
			fail: true,
		},
		{
			name:  "typed nil",
			state: (*resources.GenieAgentConfig)(nil),
			fail:  true,
		},
		{
			name:  "empty",
			state: map[string]any{"etag": ""},
			fail:  true,
		},
		{
			name:  "wrong type",
			state: map[string]any{"etag": 42.0},
			fail:  true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := RemoteEtag(tc.state)
			if tc.fail {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}
}

func TestRecoverEtagWrite(t *testing.T) {
	for _, tc := range []struct {
		name      string
		updateErr error
		remote    map[string]any
		match     bool
		wantAdopt bool
		wantReads int
	}{
		{
			name:      "applied write after timeout",
			updateErr: &apierr.APIError{StatusCode: http.StatusGatewayTimeout},
			remote:    map[string]any{"etag": "etag-2", "value": "desired"},
			match:     true,
			wantAdopt: true,
			wantReads: 1,
		},
		{
			name:      "conditional retry after applied write",
			updateErr: &apierr.APIError{StatusCode: http.StatusConflict, ErrorCode: "ABORTED"},
			remote:    map[string]any{"etag": "etag-2", "value": "desired"},
			match:     true,
			wantAdopt: true,
			wantReads: 1,
		},
		{
			name:      "concurrent edit is not adopted",
			updateErr: &apierr.APIError{StatusCode: http.StatusGatewayTimeout},
			remote:    map[string]any{"etag": "etag-2", "value": "concurrent"},
			match:     false,
			wantReads: 1,
		},
		{
			name:      "matching payload with unchanged etag is adopted",
			updateErr: &apierr.APIError{StatusCode: http.StatusGatewayTimeout},
			remote:    map[string]any{"etag": "etag-1", "value": "desired"},
			match:     true,
			wantAdopt: true,
			wantReads: 1,
		},
		{
			name:      "unmatched payload with unchanged etag is bounded",
			updateErr: &apierr.APIError{StatusCode: http.StatusGatewayTimeout},
			remote:    map[string]any{"etag": "etag-1", "value": "concurrent"},
			wantReads: 3,
		},
		{
			name:      "permanent error is not read or adopted",
			updateErr: &apierr.APIError{StatusCode: http.StatusBadRequest},
			remote:    map[string]any{"etag": "etag-2", "value": "desired"},
			match:     true,
		},
		{
			name:      "authorization error is not read or adopted",
			updateErr: &apierr.APIError{StatusCode: http.StatusForbidden},
			remote:    map[string]any{"etag": "etag-2", "value": "desired"},
			match:     true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reads := 0
			remote, adopted := recoverEtagWrite(t.Context(), "etag-1", tc.updateErr, func(context.Context) (map[string]any, error) {
				reads++
				return tc.remote, nil
			}, func(remote map[string]any) bool {
				return tc.match && remote["value"] == "desired"
			})
			require.Equal(t, tc.wantReads, reads)
			require.Equal(t, tc.wantAdopt, adopted)
			if adopted {
				require.Equal(t, tc.remote["etag"], remote["etag"])
			} else {
				require.Empty(t, remote)
			}
		})
	}

	reads := 0
	var adopted bool
	_, adopted = recoverEtagWrite(t.Context(), "etag-1", &apierr.APIError{StatusCode: http.StatusGatewayTimeout}, func(context.Context) (map[string]any, error) {
		reads++
		if reads == 1 {
			return map[string]any{"etag": "etag-1", "value": "stale"}, nil
		}
		return map[string]any{"etag": "etag-2", "value": "desired"}, nil
	}, func(remote map[string]any) bool { return remote["value"] == "desired" })
	require.True(t, adopted)
	require.Equal(t, 2, reads)

	_, adopted = recoverEtagWrite(t.Context(), "etag-1", errors.New("stream error"), func(context.Context) (map[string]any, error) {
		return map[string]any{"etag": "etag-2", "value": "desired"}, nil
	}, func(map[string]any) bool { return true })
	require.False(t, adopted)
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
			remote, adopted := recoverEtagWrite(t.Context(), "etag-1", &apierr.APIError{StatusCode: http.StatusGatewayTimeout}, func(context.Context) (any, error) {
				return tc.remote, nil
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
