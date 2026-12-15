package httptransport

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// scriptedTransport answers requests with the given statuses in order and records the method of
// each request it received.
func scriptedTransport(t *testing.T, statuses ...int) (http.RoundTripper, *[]string) {
	var received []string
	return roundTripFunc(func(r *http.Request) (*http.Response, error) {
		received = append(received, r.Method)
		require.Less(t, len(received)-1, len(statuses), "unexpected request %d", len(received))
		return &http.Response{
			StatusCode: statuses[len(received)-1],
			Body:       io.NopCloser(strings.NewReader("{}")),
			Request:    r,
		}, nil
	}), &received
}

// roundTrip sends a request through rt and returns the status and headers of the response.
func roundTrip(t *testing.T, ctx context.Context, rt http.RoundTripper, method string, body io.Reader) (int, http.Header, error) {
	req, err := http.NewRequestWithContext(ctx, method, "https://example.test/api/2.0/x", body)
	require.NoError(t, err)
	resp, err := rt.RoundTrip(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	return resp.StatusCode, resp.Header, nil
}

func TestRetryReads(t *testing.T) {
	ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
	cases := []struct {
		name     string
		method   string
		body     io.Reader
		statuses []int
		want     int
		requests []string
	}{
		{
			name:     "GET succeeds on retry",
			method:   http.MethodGet,
			statuses: []int{500, 200},
			want:     200,
			requests: []string{"GET", "GET"},
		},
		{
			name:     "GET returns the 500 after two retries",
			method:   http.MethodGet,
			statuses: []int{500, 500, 500},
			want:     500,
			requests: []string{"GET", "GET", "GET"},
		},
		{
			name:     "HEAD succeeds on retry",
			method:   http.MethodHead,
			statuses: []int{500, 200},
			want:     200,
			requests: []string{"HEAD", "HEAD"},
		},
		{
			name:     "GET not retried after 502",
			method:   http.MethodGet,
			statuses: []int{502},
			want:     502,
			requests: []string{"GET"},
		},
		{
			name:     "POST not retried",
			method:   http.MethodPost,
			body:     strings.NewReader("{}"),
			statuses: []int{500},
			want:     500,
			requests: []string{"POST"},
		},
		{
			name:     "GET with a body not retried",
			method:   http.MethodGet,
			body:     strings.NewReader("{}"),
			statuses: []int{500},
			want:     500,
			requests: []string{"GET"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			base, received := scriptedTransport(t, tc.statuses...)
			cfg := &config.Config{HTTPTransport: base}
			RetryReads(cfg)

			status, _, err := roundTrip(t, ctx, cfg.HTTPTransport, tc.method, tc.body)
			require.NoError(t, err)
			assert.Equal(t, tc.want, status)
			assert.Equal(t, tc.requests, *received)
		})
	}
}

func TestRetryReadsStopsWhenContextEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(env.Set(t.Context(), retry.IntervalMsVariable, "3600000"))
	base := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		cancel()
		return &http.Response{StatusCode: http.StatusInternalServerError, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
	})
	// An HTTP timeout longer than the pause, so that the pause starts and the cancel ends it.
	cfg := &config.Config{HTTPTransport: base, HTTPTimeoutSeconds: 7200}
	RetryReads(cfg)

	_, _, err := roundTrip(t, ctx, cfg.HTTPTransport, http.MethodGet, nil)
	assert.ErrorIs(t, err, context.Canceled)
}

func TestRetryReadsWrapsOnce(t *testing.T) {
	cfg := &config.Config{}
	RetryReads(cfg)
	wrapped := cfg.HTTPTransport
	RetryReads(cfg)
	assert.Same(t, wrapped, cfg.HTTPTransport)
}

func TestRetryReadsDefaultTransportFollowsSkipVerify(t *testing.T) {
	cfg := &config.Config{}
	RetryReads(cfg)
	rt := cfg.HTTPTransport.(*readRetrier)
	assert.Same(t, HealthChecked(false), rt.Unwrap())

	// Set after RetryReads, as resolving the config does.
	cfg.InsecureSkipVerify = true
	assert.Same(t, HealthChecked(true), rt.Unwrap())
}

func TestRetryReadsGivesUpBeforeDeadline(t *testing.T) {
	// The pause would end after the deadline, so the 500 is returned at once.
	ctx, cancel := context.WithTimeout(env.Set(t.Context(), retry.IntervalMsVariable, "3600000"), time.Minute)
	defer cancel()
	base, received := scriptedTransport(t, 500)
	// An HTTP timeout longer than the pause, so that only the deadline stops the retry.
	cfg := &config.Config{HTTPTransport: base, HTTPTimeoutSeconds: 7200}
	RetryReads(cfg)

	status, _, err := roundTrip(t, ctx, cfg.HTTPTransport, http.MethodGet, nil)
	require.NoError(t, err)
	assert.Equal(t, 500, status)
	assert.Equal(t, []string{"GET"}, *received)
}

func TestWithoutReadRetries(t *testing.T) {
	base, received := scriptedTransport(t, 500)
	cfg := &config.Config{HTTPTransport: base}
	RetryReads(cfg)

	status, _, err := roundTrip(t, t.Context(), WithoutReadRetries(cfg.HTTPTransport), http.MethodGet, nil)
	require.NoError(t, err)
	assert.Equal(t, 500, status)
	assert.Equal(t, []string{"GET"}, *received)
	assert.Same(t, HealthChecked(false), WithoutReadRetries(HealthChecked(false)))
}

func TestRetryReadsLeavesWellKnownReadsAlone(t *testing.T) {
	ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
	base, received := scriptedTransport(t, 500)
	cfg := &config.Config{HTTPTransport: base}
	RetryReads(cfg)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://example.test/.well-known/databricks-config", nil)
	require.NoError(t, err)
	resp, err := cfg.HTTPTransport.RoundTrip(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, 500, resp.StatusCode)
	assert.Equal(t, []string{"GET"}, *received)
}
