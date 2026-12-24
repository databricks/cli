package httptransport

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/retry"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// sendPublicRead sends a request through RetryPublicReads(rt) and returns the status and body of
// the answer.
// wroteRequest tells a RetryPublicReads trace that r was sent, as net/http does once the request is
// out, so that the error a test transport returns next counts as a failure after the request.
func wroteRequest(r *http.Request) {
	if trace := httptrace.ContextClientTrace(r.Context()); trace != nil && trace.WroteRequest != nil {
		trace.WroteRequest(httptrace.WroteRequestInfo{})
	}
}

func sendPublicRead(t *testing.T, rt http.RoundTripper, method string) (int, string, error) {
	ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
	req, err := http.NewRequestWithContext(ctx, method, "https://example.com/manifest.json", nil)
	require.NoError(t, err)
	resp, err := RetryPublicReads(rt, maxBufferedBody).RoundTrip(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, string(body), nil
}

func TestRetryPublicReadsRepeatsTransientStatuses(t *testing.T) {
	for _, status := range []int{500, 502, 503, 504} {
		rt, received := scriptedTransport(t, scriptedResponse{status: status}, scriptedResponse{status: http.StatusOK, body: `{"ok":true}`})
		got, body, err := sendPublicRead(t, rt, http.MethodGet)
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, got, "status %d", status)
		assert.JSONEq(t, `{"ok":true}`, body)
		assert.Len(t, *received, 2)
	}
}

func TestRetryPublicReadsRepeatsCutBody(t *testing.T) {
	rt, received := scriptedTransport(t, scriptedResponse{status: http.StatusOK, body: "0123456789", cut: true}, scriptedResponse{status: http.StatusOK, body: "0123456789"})
	_, body, err := sendPublicRead(t, rt, http.MethodGet)
	require.NoError(t, err)
	assert.Equal(t, "0123456789", body)
	assert.Len(t, *received, 2)
}

func TestRetryPublicReadsRepeatsResetConnections(t *testing.T) {
	calls := 0
	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			wroteRequest(r)
			return nil, syscall.ECONNRESET
		}
		return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody, Request: r}, nil
	})
	got, _, err := sendPublicRead(t, rt, http.MethodGet)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, got)
	assert.Equal(t, 2, calls)
}

func TestRetryPublicReadsGivesUpWithTheLastAnswer(t *testing.T) {
	rt, received := scriptedTransport(t, statuses(503, 503, 503)...)
	got, _, err := sendPublicRead(t, rt, http.MethodGet)
	require.NoError(t, err)
	assert.Equal(t, http.StatusServiceUnavailable, got)
	assert.Len(t, *received, retry.MaxRetries+1)

	calls := 0
	failing := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		wroteRequest(r)
		return nil, syscall.ECONNRESET
	})
	_, _, err = sendPublicRead(t, failing, http.MethodGet)
	assert.ErrorIs(t, err, syscall.ECONNRESET)
	assert.Equal(t, retry.MaxRetries+1, calls)
}

func TestRetryPublicReadsLeavesOtherAnswersAndMethods(t *testing.T) {
	for _, status := range []int{404, 429} {
		rt, received := scriptedTransport(t, statuses(status)...)
		got, _, err := sendPublicRead(t, rt, http.MethodGet)
		require.NoError(t, err)
		assert.Equal(t, status, got)
		assert.Len(t, *received, 1)
	}

	rt, received := scriptedTransport(t, statuses(503)...)
	got, _, err := sendPublicRead(t, rt, http.MethodPost)
	require.NoError(t, err)
	assert.Equal(t, http.StatusServiceUnavailable, got)
	assert.Len(t, *received, 1)
}

func TestRetryPublicReadsLeavesRefusedConnections(t *testing.T) {
	calls := 0
	rt := roundTripFunc(func(*http.Request) (*http.Response, error) {
		calls++
		return nil, syscall.ECONNREFUSED
	})
	_, _, err := sendPublicRead(t, rt, http.MethodGet)
	assert.ErrorIs(t, err, syscall.ECONNREFUSED)
	assert.Equal(t, 1, calls)
}

func TestRetryPublicReadsStopsBeforeTheDeadline(t *testing.T) {
	// The real pauses: an interval override in the environment would let the retry fit.
	t.Setenv(retry.IntervalMsVariable, "")
	// No interval override: the first pause is 1s, longer than the time left.
	ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer cancel()
	rt, received := scriptedTransport(t, statuses(503, 200)...)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://example.com/manifest.json", nil)
	require.NoError(t, err)
	resp, err := RetryPublicReads(rt, maxBufferedBody).RoundTrip(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)
	assert.Len(t, *received, 1)
}

func TestRetryPublicReadsStreamsLargeBodies(t *testing.T) {
	large := strings.Repeat("x", maxBufferedBody+10)
	rt, received := scriptedTransport(t, scriptedResponse{status: http.StatusServiceUnavailable, body: large})
	got, body, err := sendPublicRead(t, rt, http.MethodGet)
	require.NoError(t, err)
	assert.Equal(t, http.StatusServiceUnavailable, got)
	assert.Len(t, body, len(large))
	assert.Len(t, *received, 1)
}

func TestRetryPublicReadsRepeatsResetsSeenAsFailedReads(t *testing.T) {
	calls := 0
	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			wroteRequest(r)
			// What a reset looks like on Windows, where it is WSAECONNRESET.
			return nil, &net.OpError{Op: "read", Net: "tcp", Err: errors.New("wsarecv: An existing connection was forcibly closed by the remote host.")}
		}
		return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody, Request: r}, nil
	})
	got, _, err := sendPublicRead(t, rt, http.MethodGet)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, got)
	assert.Equal(t, 2, calls)
}

func TestRetryPublicReadsRepeatsHead(t *testing.T) {
	rt, received := scriptedTransport(t, statuses(503, 200)...)
	got, _, err := sendPublicRead(t, rt, http.MethodHead)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, got)
	assert.Equal(t, []string{http.MethodHead, http.MethodHead}, *received)
}

func TestRetryPublicReadsLeavesCutBodiesOfOtherStatuses(t *testing.T) {
	for _, status := range []int{403, 404, 429} {
		rt, received := scriptedTransport(t, scriptedResponse{status: status, body: "0123456789", cut: true})
		req, err := http.NewRequestWithContext(env.Set(t.Context(), retry.IntervalMsVariable, "1"), http.MethodGet, "https://example.com/x", nil)
		require.NoError(t, err)
		resp, err := RetryPublicReads(rt, 1<<20).RoundTrip(req)
		require.NoError(t, err)
		_, err = io.ReadAll(resp.Body)
		resp.Body.Close()
		assert.ErrorIs(t, err, io.ErrUnexpectedEOF, "status %d", status)
		assert.Len(t, *received, 1, "status %d", status)
	}
}

func TestRetryPublicReadsStopsBeforeCancelAt(t *testing.T) {
	// The real pauses: an interval override in the environment would let the retry fit.
	t.Setenv(retry.IntervalMsVariable, "")
	ctx := WithCancelAt(t.Context(), func() (time.Time, bool) { return time.Now().Add(500 * time.Millisecond), true })
	rt, received := scriptedTransport(t, statuses(503, 200)...)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://example.com/manifest.json", nil)
	require.NoError(t, err)
	resp, err := RetryPublicReads(rt, 1<<20).RoundTrip(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)
	assert.Len(t, *received, 1)
}

func TestRetryPublicReadsStreamsBodiesOverTheCallersCap(t *testing.T) {
	// A 1 MiB cap, as the skills and localenv clients pass.
	const capBytes = 1 << 20
	// The scripted cut comes after half the body, so this one is cut past the cap.
	large := strings.Repeat("x", 2*capBytes+10)
	for _, sr := range []scriptedResponse{
		{status: http.StatusServiceUnavailable, body: large},
		{status: http.StatusOK, body: large, cut: true},
	} {
		rt, received := scriptedTransport(t, sr)
		req, err := http.NewRequestWithContext(env.Set(t.Context(), retry.IntervalMsVariable, "1"), http.MethodGet, "https://example.com/x", nil)
		require.NoError(t, err)
		resp, err := RetryPublicReads(rt, capBytes).RoundTrip(req)
		require.NoError(t, err)
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if sr.cut {
			assert.ErrorIs(t, err, io.ErrUnexpectedEOF)
			assert.Len(t, body, len(large)/2)
		} else {
			require.NoError(t, err)
			assert.Len(t, body, len(large))
		}
		assert.Equal(t, sr.status, resp.StatusCode)
		assert.Len(t, *received, 1)
	}
}

func TestRetryPublicReadsLeavesAnswersWithRetryAfter(t *testing.T) {
	rt, received := scriptedTransport(t, scriptedResponse{status: http.StatusServiceUnavailable}, scriptedResponse{status: http.StatusOK})
	wrapped := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		resp, err := rt.RoundTrip(r)
		if err == nil && resp.StatusCode == http.StatusServiceUnavailable {
			resp.Header.Set("Retry-After", "30")
		}
		return resp, err
	})
	got, _, err := sendPublicRead(t, wrapped, http.MethodGet)
	require.NoError(t, err)
	assert.Equal(t, http.StatusServiceUnavailable, got)
	assert.Len(t, *received, 1)
}

func TestRetryPublicReadsLeavesResetsBeforeTheRequestIsOut(t *testing.T) {
	// A reset while connecting, or a read failing in the TLS handshake: the request never went out.
	calls := 0
	rt := roundTripFunc(func(*http.Request) (*http.Response, error) {
		calls++
		return nil, &net.OpError{Op: "read", Net: "tcp", Err: syscall.ECONNRESET}
	})
	_, _, err := sendPublicRead(t, rt, http.MethodGet)
	assert.ErrorIs(t, err, syscall.ECONNRESET)
	assert.Equal(t, 1, calls)
}

func TestRetryPublicReadsLeavesRequestsWithABody(t *testing.T) {
	rt, received := scriptedTransport(t, statuses(503, 200)...)
	req, err := http.NewRequestWithContext(env.Set(t.Context(), retry.IntervalMsVariable, "1"), http.MethodGet, "https://example.com/x", strings.NewReader("q"))
	require.NoError(t, err)
	resp, err := RetryPublicReads(rt, maxBufferedBody).RoundTrip(req)
	require.NoError(t, err)
	resp.Body.Close()
	assert.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)
	assert.Len(t, *received, 1)
}
