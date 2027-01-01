package httptransport

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/httpclient"
	"github.com/databricks/databricks-sdk-go/retries"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// scriptedResponse is one answer of scriptedTransport.
type scriptedResponse struct {
	status int
	// body defaults to "{}".
	body        string
	contentType string
	// cut makes reading the body fail with io.ErrUnexpectedEOF after half of it.
	cut bool
}

// scriptedTransport answers requests with the given responses in order and records the method of
// each request it received.
func scriptedTransport(t *testing.T, responses ...scriptedResponse) (http.RoundTripper, *[]string) {
	var received []string
	return roundTripFunc(func(r *http.Request) (*http.Response, error) {
		received = append(received, r.Method)
		require.Less(t, len(received)-1, len(responses), "unexpected request %d", len(received))
		sr := responses[len(received)-1]
		if sr.body == "" {
			sr.body = "{}"
		}
		var body io.Reader = strings.NewReader(sr.body)
		if sr.cut {
			body = io.MultiReader(strings.NewReader(sr.body[:len(sr.body)/2]), errReader{io.ErrUnexpectedEOF})
		}
		header := http.Header{}
		if sr.contentType != "" {
			header.Set("Content-Type", sr.contentType)
		}
		return &http.Response{
			StatusCode:    sr.status,
			Header:        header,
			Body:          io.NopCloser(body),
			ContentLength: int64(len(sr.body)),
			Request:       r,
		}, nil
	}), &received
}

// statuses returns scripted responses with the given statuses and the default body.
func statuses(codes ...int) []scriptedResponse {
	var out []scriptedResponse
	for _, code := range codes {
		out = append(out, scriptedResponse{status: code})
	}
	return out
}

// roundTrip sends a request through rt and returns the status and headers of the response.
func roundTrip(t *testing.T, ctx context.Context, rt http.RoundTripper, method string, body io.Reader) (int, http.Header, error) {
	resp, err := sendRead(t, ctx, rt, method, body)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	return resp.StatusCode, resp.Header, nil
}

func sendRead(t *testing.T, ctx context.Context, rt http.RoundTripper, method string, body io.Reader) (*http.Response, error) {
	return sendTo(t, ctx, rt, method, "/api/2.0/x", body)
}

// sendTo sends a request to path through rt, as the SDK sends an API call.
func sendTo(t *testing.T, ctx context.Context, rt http.RoundTripper, method, path string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, "https://example.test"+path, body)
	require.NoError(t, err)
	// What the SDK sends for API calls whose response it decodes as JSON.
	req.Header.Set("Accept", "application/json")
	return rt.RoundTrip(req)
}

func TestRetryReads(t *testing.T) {
	ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
	cases := []struct {
		name      string
		method    string
		body      io.Reader
		responses []scriptedResponse
		want      int
		requests  []string
	}{
		{
			name:      "GET succeeds on retry",
			method:    http.MethodGet,
			responses: statuses(500, 200),
			want:      200,
			requests:  []string{"GET", "GET"},
		},
		{
			name:      "GET returns the 500 after two retries",
			method:    http.MethodGet,
			responses: statuses(500, 500, 500),
			want:      500,
			requests:  []string{"GET", "GET", "GET"},
		},
		{
			name:      "HEAD succeeds on retry",
			method:    http.MethodHead,
			responses: statuses(500, 200),
			want:      200,
			requests:  []string{"HEAD", "HEAD"},
		},
		{
			name:      "GET succeeds on retry after 502",
			method:    http.MethodGet,
			responses: statuses(502, 200),
			want:      200,
			requests:  []string{"GET", "GET"},
		},
		{
			name:      "GET returns the 504 after two retries",
			method:    http.MethodGet,
			responses: statuses(504, 504, 504),
			want:      504,
			requests:  []string{"GET", "GET", "GET"},
		},
		{
			name:   "GET 504 the SDK retries passed through",
			method: http.MethodGet,
			responses: []scriptedResponse{
				{
					status:      504,
					body:        `{"error_code": "DEADLINE_EXCEEDED", "message": "deadline exceeded"}`,
					contentType: "application/json",
				},
			},
			want:     504,
			requests: []string{"GET"},
		},
		{
			name:   "GET 500 the SDK retries as transient passed through",
			method: http.MethodGet,
			responses: []scriptedResponse{
				{
					status:      500,
					body:        `{"error_code": "INTERNAL_ERROR", "message": "REQUEST_LIMIT_EXCEEDED: too many requests"}`,
					contentType: "application/json",
				},
			},
			want:     500,
			requests: []string{"GET"},
		},
		{
			name:      "GET not retried after 503",
			method:    http.MethodGet,
			responses: statuses(503),
			want:      503,
			requests:  []string{"GET"},
		},
		{
			name:   "GET succeeds on retry after a cut-off body",
			method: http.MethodGet,
			responses: []scriptedResponse{
				{
					status: 200,
					body:   `{"path": "/x"}`,
					cut:    true,
				},
				{
					status: 200,
				},
			},
			want:     200,
			requests: []string{"GET", "GET"},
		},
		{
			name:      "POST not retried",
			method:    http.MethodPost,
			body:      strings.NewReader("{}"),
			responses: statuses(500),
			want:      500,
			requests:  []string{"POST"},
		},
		{
			name:      "GET with a body not retried",
			method:    http.MethodGet,
			body:      strings.NewReader("{}"),
			responses: statuses(500),
			want:      500,
			requests:  []string{"GET"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			base, received := scriptedTransport(t, tc.responses...)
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
	base, received := scriptedTransport(t, statuses(500)...)
	// An HTTP timeout longer than the pause, so that only the deadline stops the retry.
	cfg := &config.Config{HTTPTransport: base, HTTPTimeoutSeconds: 7200}
	RetryReads(cfg)

	status, _, err := roundTrip(t, ctx, cfg.HTTPTransport, http.MethodGet, nil)
	require.NoError(t, err)
	assert.Equal(t, 500, status)
	assert.Equal(t, []string{"GET"}, *received)
}

func TestRetryReadsHTTPTimeoutCountsFakePauses(t *testing.T) {
	ctx, cancel := retry.WithTimeout(env.Set(t.Context(), retry.FakeClockVariable, "1"), time.Hour)
	defer cancel()
	base, received := scriptedTransport(t, statuses(500, 500, 500)...)
	// After the 1s pause, the 2s one would end at the 3s timeout, so the second 500 is returned.
	cfg := &config.Config{HTTPTransport: base, HTTPTimeoutSeconds: 3}
	RetryReads(cfg)

	status, _, err := roundTrip(t, ctx, cfg.HTTPTransport, http.MethodGet, nil)
	require.NoError(t, err)
	assert.Equal(t, 500, status)
	assert.Equal(t, []string{"GET", "GET"}, *received)
}

func TestRetryReadsPausesForRealOutsideFakeLimits(t *testing.T) {
	// Without a fake time limit, the read may be under an SDK waiter's real timer.
	ctx := env.Set(env.Set(t.Context(), retry.FakeClockVariable, "1"), retry.IntervalMsVariable, "200")
	base, received := scriptedTransport(t, statuses(500, 200)...)
	cfg := &config.Config{HTTPTransport: base, HTTPTimeoutSeconds: 60}
	RetryReads(cfg)

	start := time.Now()
	status, _, err := roundTrip(t, ctx, cfg.HTTPTransport, http.MethodGet, nil)
	require.NoError(t, err)
	assert.Equal(t, 200, status)
	assert.Len(t, *received, 2)
	assert.GreaterOrEqual(t, time.Since(start), 200*time.Millisecond)
}

func TestWithoutReadRetries(t *testing.T) {
	base, received := scriptedTransport(t, statuses(500)...)
	cfg := &config.Config{HTTPTransport: base}
	RetryReads(cfg)

	status, _, err := roundTrip(t, t.Context(), WithoutReadRetries(cfg.HTTPTransport), http.MethodGet, nil)
	require.NoError(t, err)
	assert.Equal(t, 500, status)
	assert.Equal(t, []string{"GET"}, *received)
	assert.Same(t, HealthChecked(false), WithoutReadRetries(HealthChecked(false)))
}

func TestDisableRetries(t *testing.T) {
	base, received := scriptedTransport(t, statuses(500)...)
	cfg := &config.Config{HTTPTransport: base}
	RetryReads(cfg)

	clientCfg := httpclient.ClientConfig{Transport: cfg.HTTPTransport}
	DisableRetries(&clientCfg)

	status, _, err := roundTrip(t, t.Context(), clientCfg.Transport, http.MethodGet, nil)
	require.NoError(t, err)
	assert.Equal(t, 500, status)
	assert.Equal(t, []string{"GET"}, *received)
	assert.False(t, clientCfg.ErrorRetriable(t.Context(), errors.New("retry")))
	assert.Empty(t, clientCfg.TransientErrors)
	assert.Equal(t, time.Nanosecond, clientCfg.RetryTimeout)
}

func TestRetryReadsLeavesWellKnownReadsAlone(t *testing.T) {
	ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
	base, received := scriptedTransport(t, statuses(500)...)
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

func TestRetryReadsReturnsTheBody(t *testing.T) {
	ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
	base, _ := scriptedTransport(t,
		scriptedResponse{status: 200, body: `{"a": 1}`, cut: true},
		scriptedResponse{status: 200, body: `{"a": 2}`},
	)
	cfg := &config.Config{HTTPTransport: base}
	RetryReads(cfg)

	resp, err := sendRead(t, ctx, cfg.HTTPTransport, http.MethodGet, nil)
	require.NoError(t, err)
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.JSONEq(t, `{"a": 2}`, string(body))
}

func TestRetryReadsGivesUpOnACutOffBody(t *testing.T) {
	ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
	cut := scriptedResponse{status: 200, body: `{"a": 1}`, cut: true}
	base, received := scriptedTransport(t, cut, cut, cut)
	cfg := &config.Config{HTTPTransport: base}
	RetryReads(cfg)

	resp, err := sendRead(t, ctx, cfg.HTTPTransport, http.MethodGet, nil)
	require.NoError(t, err)
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	assert.ErrorIs(t, err, io.ErrUnexpectedEOF)
	assert.Equal(t, `{"a"`, string(body))
	assert.Len(t, *received, 3)
}

func TestRetryReadsStreamsLargeBodies(t *testing.T) {
	ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
	large := strings.Repeat("x", maxBufferedBody+2)
	cases := []struct {
		name          string
		contentLength int64
	}{
		{
			name:          "known length",
			contentLength: int64(len(large)),
		},
		{
			name:          "unknown length",
			contentLength: -1,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			base := roundTripFunc(func(r *http.Request) (*http.Response, error) {
				calls++
				return &http.Response{
					StatusCode:    http.StatusOK,
					Body:          io.NopCloser(io.MultiReader(strings.NewReader(large), errReader{io.ErrUnexpectedEOF})),
					ContentLength: tc.contentLength,
					Request:       r,
				}, nil
			})
			cfg := &config.Config{HTTPTransport: base}
			RetryReads(cfg)

			resp, err := sendRead(t, ctx, cfg.HTTPTransport, http.MethodGet, nil)
			require.NoError(t, err)
			defer resp.Body.Close()
			body, err := io.ReadAll(resp.Body)
			assert.ErrorIs(t, err, io.ErrUnexpectedEOF)
			assert.Equal(t, large, string(body))
			assert.Equal(t, 1, calls)
		})
	}
}

func TestRetryReadsKeepsTheErrorOfACutOffErrorBody(t *testing.T) {
	ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
	cut := scriptedResponse{status: 502, body: `{"error_code": "BAD_GATEWAY"}`, cut: true}
	base, received := scriptedTransport(t, cut, cut, cut)
	cfg := &config.Config{HTTPTransport: base}
	RetryReads(cfg)

	resp, err := sendRead(t, ctx, cfg.HTTPTransport, http.MethodGet, nil)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, 502, resp.StatusCode)
	_, err = io.ReadAll(resp.Body)
	assert.ErrorIs(t, err, io.ErrUnexpectedEOF)
	assert.Len(t, *received, 3)
}

func TestRetryReadsRetriesACutOffErrorBodyTheSDKWouldRetry(t *testing.T) {
	// A complete 504 with "deadline exceeded" is the SDK's to retry, but a cut-off one would fail
	// in the SDK on reading the body, so it is retried here.
	ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
	cut := scriptedResponse{
		status: 504,
		// The message comes first, so the half that arrives before the cut still holds it.
		body:        `{"message": "deadline exceeded", "error_code": "DEADLINE_EXCEEDED", "details": [{"reason": "padding to put the cut after the message"}]}`,
		contentType: "application/json",
		cut:         true,
	}
	base, received := scriptedTransport(t, cut, scriptedResponse{status: 200})
	cfg := &config.Config{HTTPTransport: base}
	RetryReads(cfg)

	status, _, err := roundTrip(t, ctx, cfg.HTTPTransport, http.MethodGet, nil)
	require.NoError(t, err)
	assert.Equal(t, 200, status)
	assert.Len(t, *received, 2)
}

func TestRetryReadsReadsAheadJSONResponsesWithoutAccept(t *testing.T) {
	// Without an Accept header, a JSON response is still buffered by the SDK, so a cut-off one is
	// retried; a response of another type streams through.
	ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
	for _, tc := range []struct {
		name        string
		contentType string
		requests    int
		wantErr     error
	}{
		{
			name:        "JSON",
			contentType: "application/json; charset=utf-8",
			requests:    2,
		},
		{
			name:        "other type",
			contentType: "text/plain",
			requests:    1,
			wantErr:     io.ErrUnexpectedEOF,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cut := scriptedResponse{status: 200, body: `{"a": 1}`, contentType: tc.contentType, cut: true}
			base, received := scriptedTransport(t, cut, scriptedResponse{status: 200, body: `{"a": 1}`, contentType: tc.contentType})
			cfg := &config.Config{HTTPTransport: base}
			RetryReads(cfg)

			req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://example.test/api/2.0/x", nil)
			require.NoError(t, err)
			resp, err := cfg.HTTPTransport.RoundTrip(req)
			require.NoError(t, err)
			defer resp.Body.Close()
			_, err = io.ReadAll(resp.Body)
			if tc.wantErr != nil {
				assert.ErrorIs(t, err, tc.wantErr)
			} else {
				assert.NoError(t, err)
			}
			assert.Len(t, *received, tc.requests)
		})
	}
}

func TestRetryReadsStreamsBodiesTheSDKStreams(t *testing.T) {
	ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
	base, received := scriptedTransport(t, scriptedResponse{status: 200, body: "file contents", cut: true})
	cfg := &config.Config{HTTPTransport: base}
	RetryReads(cfg)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://example.test/api/2.0/fs/files/x", nil)
	require.NoError(t, err)
	req.Header.Set("Accept", "application/octet-stream")
	resp, err := cfg.HTTPTransport.RoundTrip(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	_, err = io.ReadAll(resp.Body)
	assert.ErrorIs(t, err, io.ErrUnexpectedEOF)
	assert.Len(t, *received, 1)
}

// trickleReader gives one byte per read, every interval, up to size bytes.
type trickleReader struct {
	interval time.Duration
	size     int
	read     int
}

func (r *trickleReader) Read(p []byte) (int, error) {
	if r.read >= r.size {
		return 0, io.EOF
	}
	time.Sleep(r.interval)
	p[0] = 'x'
	r.read++
	return 1, nil
}

func TestRetryReadsHandsOverASlowBody(t *testing.T) {
	// The body takes 2s in all, longer than the 1s inactivity timeout, though every read is quick.
	// RoundTrip must return it well before the timeout so the SDK's reads extend it.
	body := &trickleReader{interval: 100 * time.Millisecond, size: 20}
	base := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode:    http.StatusOK,
			Body:          io.NopCloser(body),
			ContentLength: -1,
			Request:       r,
		}, nil
	})
	cfg := &config.Config{HTTPTransport: base, HTTPTimeoutSeconds: 1}
	RetryReads(cfg)

	resp, err := sendRead(t, t.Context(), cfg.HTTPTransport, http.MethodGet, nil)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Less(t, body.read, body.size)
	got, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Equal(t, strings.Repeat("x", body.size), string(got))
}

func TestRetryReadsStopsWhenTheContextIsCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls := 0
	base := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		cancel()
		return &http.Response{
			StatusCode:    http.StatusOK,
			Header:        http.Header{"Content-Type": {"application/json"}},
			Body:          io.NopCloser(errReader{context.Canceled}),
			ContentLength: -1,
			Request:       r,
		}, nil
	})
	cfg := &config.Config{HTTPTransport: base}
	RetryReads(cfg)

	resp, err := sendRead(t, ctx, cfg.HTTPTransport, http.MethodGet, nil)
	require.NoError(t, err)
	defer resp.Body.Close()
	_, err = io.ReadAll(resp.Body)
	assert.ErrorIs(t, err, context.Canceled)
	assert.Equal(t, 1, calls)
}

func TestRetryReadsStopsBeforeFakeDeadline(t *testing.T) {
	// The pauses are 1s and 2s. A retry whose pause would reach the fake deadline returns the
	// failed answer rather than a deadline error.
	for _, tc := range []struct {
		timeout time.Duration
		reads   int
	}{
		{timeout: 2500 * time.Millisecond, reads: 2}, // 1.5s are left after the 1s pause
		{timeout: 3 * time.Second, reads: 2},         // the 2s pause would use the rest exactly
		{timeout: 3100 * time.Millisecond, reads: 3}, // both pauses fit
	} {
		ctx, cancel := retry.WithTimeout(env.Set(t.Context(), retry.FakeClockVariable, "1"), tc.timeout)
		base, received := scriptedTransport(t, statuses(500, 500, 500)...)
		cfg := &config.Config{HTTPTransport: base, HTTPTimeoutSeconds: 60}
		RetryReads(cfg)

		status, _, err := roundTrip(t, ctx, cfg.HTTPTransport, http.MethodGet, nil)
		cancel()
		require.NoError(t, err, "timeout %s", tc.timeout)
		assert.Equal(t, 500, status, "timeout %s", tc.timeout)
		assert.Len(t, *received, tc.reads, "timeout %s", tc.timeout)
	}
}

func TestRetryReadsUnderSDKWaiterPauseForRealInsideFakeLimits(t *testing.T) {
	// A fake limit around an SDK waiter, such as the direct engine's wait cap, doesn't put the
	// waiter's read retries on the fake clock; the CLI's own copies of the waiters stay on it.
	ctx, cancel := retry.WithTimeout(env.Set(env.Set(t.Context(), retry.FakeClockVariable, "1"), retry.IntervalMsVariable, "200"), time.Hour)
	defer cancel()
	for _, tc := range []struct {
		name      string
		userAgent string
		inPoll    bool
		real      bool
	}{
		{name: "SDK waiter", userAgent: "databricks-sdk-go/0.218.0 sdk-feature/long-running", real: true},
		{name: "other read", userAgent: "databricks-sdk-go/0.218.0", real: false},
		{name: "CLI copy of a waiter", userAgent: "databricks-sdk-go/0.218.0 sdk-feature/long-running", inPoll: true, real: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base, received := scriptedTransport(t, statuses(500, 200)...)
			cfg := &config.Config{HTTPTransport: base, HTTPTimeoutSeconds: 60}
			RetryReads(cfg)
			send := func(ctx context.Context) time.Duration {
				req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://example.test/api/2.0/x", nil)
				require.NoError(t, err)
				req.Header.Set("Accept", "application/json")
				req.Header.Set("User-Agent", tc.userAgent)
				start := time.Now()
				resp, err := cfg.HTTPTransport.RoundTrip(req)
				require.NoError(t, err)
				resp.Body.Close()
				assert.Equal(t, 200, resp.StatusCode)
				return time.Since(start)
			}
			var elapsed time.Duration
			if tc.inPoll {
				_, err := retry.Poll(ctx, time.Hour, func(ctx context.Context) (*struct{}, *retries.Err) {
					elapsed = send(ctx)
					return &struct{}{}, nil
				})
				require.NoError(t, err)
			} else {
				elapsed = send(ctx)
			}
			assert.Len(t, *received, 2)
			if tc.real {
				assert.GreaterOrEqual(t, elapsed, 200*time.Millisecond)
			} else {
				assert.Less(t, elapsed, 200*time.Millisecond)
			}
		})
	}
}
