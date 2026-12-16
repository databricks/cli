package client

import (
	"context"
	"io"
	"net/http"
	"net/http/httptrace"
	"sync"
)

// StartupTransport sends the requests of one attempt to create a ProxyCommand child's workspace
// client, so that they end with the attempt. U2M auth discovers the OAuth endpoints and refreshes
// the token on a context of its own, which the attempt's context cannot cancel, but it sends
// these requests with the transport the config's owner set.
//
// Until [StartupTransport.Release], its requests end when the attempt's context ends or
// [StartupTransport.Abort] is called, with one exception: a request other than GET or HEAD that
// has been sent in full runs to completion. The server may already have acted on it, as on a
// token refresh, which rotates the single-use refresh token: ending it would lose the new token.
// After Release, it passes requests to its base unchanged.
type StartupTransport struct {
	base http.RoundTripper

	// stopFollowing stops ending the attempt's requests when the attempt's context ends.
	stopFollowing func() bool

	// mu guards released and cause, and orders inflight.Add before Abort's inflight.Wait.
	mu       sync.Mutex
	released bool
	// done is closed when the attempt's requests must end. cause, set before done is closed, is
	// the cause of their failure.
	done     chan struct{}
	cause    error
	inflight sync.WaitGroup
}

// NewStartupTransport returns a transport that sends requests with base, and ends them when ctx
// ends until it is released.
func NewStartupTransport(ctx context.Context, base http.RoundTripper) *StartupTransport {
	t := &StartupTransport{
		base: base,
		done: make(chan struct{}),
	}
	t.stopFollowing = context.AfterFunc(ctx, func() { t.end(context.Cause(ctx)) })
	return t
}

// end closes done with cause, unless it is closed already.
func (t *StartupTransport) end(cause error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	select {
	case <-t.done:
	default:
		t.cause = cause
		close(t.done)
	}
}

func (t *StartupTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	t.mu.Lock()
	if t.released {
		t.mu.Unlock()
		return t.base.RoundTrip(req)
	}
	select {
	case <-t.done:
		cause := t.cause
		t.mu.Unlock()
		return nil, cause
	default:
	}
	t.inflight.Add(1)
	t.mu.Unlock()

	ctx, cancel := context.WithCancelCause(req.Context())
	// sentMu orders sent against the cancel below, so that a request reported sent is not ended.
	var sentMu sync.Mutex
	sent := false
	if req.Method != http.MethodGet && req.Method != http.MethodHead {
		ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
			WroteRequest: func(httptrace.WroteRequestInfo) {
				sentMu.Lock()
				sent = true
				sentMu.Unlock()
			},
		})
	}
	finished := make(chan struct{})
	go func() {
		select {
		case <-t.done:
			sentMu.Lock()
			if !sent {
				// t.cause is set before done is closed.
				cancel(t.cause)
			}
			sentMu.Unlock()
		case <-finished:
		}
	}()
	end := sync.OnceFunc(func() {
		close(finished)
		cancel(nil)
		t.inflight.Done()
	})
	resp, err := t.base.RoundTrip(req.WithContext(ctx))
	if err != nil {
		end()
		return nil, err
	}
	resp.Body = &startupBody{ReadCloser: resp.Body, end: end}
	return resp, nil
}

// Release ends the binding to the attempt once the attempt has succeeded: the workspace client
// keeps the transport for the rest of the command, which runs past the attempt's context. A
// request still in flight, such as an asynchronous token refresh, is left to finish.
func (t *StartupTransport) Release() {
	t.stopFollowing()
	t.mu.Lock()
	t.released = true
	t.mu.Unlock()
}

// Abort ends the attempt's requests once the attempt has failed, except those that run to
// completion once sent, and returns when none is in flight: the attempt may have stopped waiting
// for a token refresh, which must get its answer before the process exits. A request started
// later fails.
func (t *StartupTransport) Abort() {
	t.end(context.Canceled)
	t.inflight.Wait()
}

// startupBody calls end once the response has been read in full or closed: until then, the
// request is in flight.
type startupBody struct {
	io.ReadCloser
	end func()
}

func (b *startupBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err != nil {
		b.end()
	}
	return n, err
}

func (b *startupBody) Close() error {
	err := b.ReadCloser.Close()
	b.end()
	return err
}
