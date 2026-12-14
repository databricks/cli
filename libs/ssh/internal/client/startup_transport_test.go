package client

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// hangingServer answers a request to /hang with its headers and then holds the body open until
// the client ends the request, and any other request with "ok". It counts the requests it gets.
func hangingServer(t *testing.T) (*httptest.Server, *atomic.Int32) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Path != "/hang" {
			_, _ = io.WriteString(w, "ok")
			return
		}
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	t.Cleanup(srv.Close)
	return srv, &requests
}

func get(t *testing.T, rt http.RoundTripper, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
	require.NoError(t, err)
	return rt.RoundTrip(req)
}

// assertGetFails asserts that a request sent with rt fails with target.
func assertGetFails(t *testing.T, rt http.RoundTripper, url string, target error) {
	resp, err := get(t, rt, url)
	if err == nil {
		resp.Body.Close()
	}
	assert.ErrorIs(t, err, target)
}

// The attempt's requests end when its context does, although they are sent on another one.
func TestStartupTransportEndsRequestsWithAttempt(t *testing.T) {
	srv, _ := hangingServer(t)
	errAttemptEnded := errors.New("attempt ended")
	ctx, cancel := context.WithCancelCause(t.Context())
	transport := NewStartupTransport(ctx, &http.Transport{})

	resp, err := get(t, transport, srv.URL+"/hang")
	require.NoError(t, err)
	defer resp.Body.Close()
	cancel(errAttemptEnded)
	_, err = io.ReadAll(resp.Body)
	assert.ErrorIs(t, err, errAttemptEnded)

	assertGetFails(t, transport, srv.URL, errAttemptEnded)
}

// Abort returns only once no request of the attempt is in flight, and fails later ones without
// sending them.
func TestStartupTransportAbortWaitsForRequestsInFlight(t *testing.T) {
	srv, requests := hangingServer(t)
	transport := NewStartupTransport(t.Context(), &http.Transport{})

	resp, err := get(t, transport, srv.URL+"/hang")
	require.NoError(t, err)

	aborted := make(chan struct{})
	go func() {
		transport.Abort()
		close(aborted)
	}()
	// The read fails once Abort has ended the request, which is still in flight until the
	// body is closed.
	_, err = io.ReadAll(resp.Body)
	require.ErrorIs(t, err, context.Canceled)
	select {
	case <-aborted:
	case <-time.After(5 * time.Second):
		t.Fatal("Abort did not return after the request ended")
	}
	require.NoError(t, resp.Body.Close())

	assertGetFails(t, transport, srv.URL, context.Canceled)
	assert.Equal(t, int32(1), requests.Load())
}

// A POST sent in full, such as a token refresh the server may already have acted on, runs to
// completion after the attempt ends, and Abort waits for its answer.
func TestStartupTransportKeepsSentPost(t *testing.T) {
	received := make(chan struct{})
	answer := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(received)
		<-answer
		_, _ = io.WriteString(w, "token")
	}))
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithCancel(t.Context())
	transport := NewStartupTransport(ctx, &http.Transport{})

	// The transport's own trace hook runs before this one, so sent means the transport has seen
	// the request sent.
	sent := make(chan struct{})
	reqCtx := httptrace.WithClientTrace(t.Context(), &httptrace.ClientTrace{
		WroteRequest: func(httptrace.WroteRequestInfo) { close(sent) },
	})
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, srv.URL, strings.NewReader("refresh_token=rt"))
	require.NoError(t, err)
	type result struct {
		body string
		err  error
	}
	done := make(chan result, 1)
	go func() {
		resp, err := transport.RoundTrip(req)
		if err != nil {
			done <- result{err: err}
			return
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		done <- result{body: string(body), err: err}
	}()
	<-received
	<-sent
	cancel()

	aborted := make(chan struct{})
	go func() {
		transport.Abort()
		close(aborted)
	}()
	select {
	case <-aborted:
		t.Fatal("Abort returned while the sent request was in flight")
	case <-time.After(100 * time.Millisecond):
	}

	close(answer)
	res := <-done
	require.NoError(t, res.err)
	assert.Equal(t, "token", res.body)
	select {
	case <-aborted:
	case <-time.After(5 * time.Second):
		t.Fatal("Abort did not return after the request ended")
	}
}

// A response read in full is no longer in flight, even before its body is closed.
func TestStartupTransportAbortAfterResponseRead(t *testing.T) {
	srv, _ := hangingServer(t)
	transport := NewStartupTransport(t.Context(), &http.Transport{})

	resp, err := get(t, transport, srv.URL)
	require.NoError(t, err)
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Equal(t, "ok", string(body))
	transport.Abort()
}

// Once released, the transport serves the rest of the command: neither its requests nor one
// still in flight end with the attempt.
func TestStartupTransportRelease(t *testing.T) {
	srv, _ := hangingServer(t)
	ctx, cancel := context.WithCancel(t.Context())
	transport := NewStartupTransport(ctx, &http.Transport{})

	inFlight, err := get(t, transport, srv.URL+"/hang") //nolint:bodyclose // Closed by the defer below.
	require.NoError(t, err)
	defer inFlight.Body.Close()
	transport.Release()
	cancel()

	resp, err := get(t, transport, srv.URL)
	require.NoError(t, err)
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Equal(t, "ok", string(body))

	// The request still in flight was not ended: its body has nothing to read yet.
	read := make(chan error, 1)
	go func() {
		_, err := inFlight.Body.Read(make([]byte, 1))
		read <- err
	}()
	select {
	case err := <-read:
		t.Fatalf("the request in flight ended with the attempt: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
}
