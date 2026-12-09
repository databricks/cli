package client

import (
	"context"
	"io"
	"net/http"
	"sync"
)

// StartupTransport sends the requests of one attempt to create a ProxyCommand child's workspace
// client, so that they end with the attempt. U2M auth discovers the OAuth endpoints and refreshes
// the token on a context of its own, which the attempt's context cannot cancel, but it sends
// these requests with the transport the config's owner set. Binding them here is what keeps a
// token refresh from outliving the attempt that started it.
//
// Until [StartupTransport.Release], its requests end when the attempt's context ends or
// [StartupTransport.Abort] is called. After Release, it passes requests to its base unchanged.
type StartupTransport struct {
	base http.RoundTripper

	// aborted ends when the attempt's requests must end. Its cause is the cause of their failure.
	aborted context.Context
	abort   context.CancelCauseFunc
	// stopFollowing stops ending aborted when the attempt's context ends.
	stopFollowing func() bool

	// mu orders inflight.Add before Abort's inflight.Wait.
	mu       sync.Mutex
	released bool
	inflight sync.WaitGroup
}

// NewStartupTransport returns a transport that sends requests with base, and ends them when ctx
// ends until it is released.
func NewStartupTransport(ctx context.Context, base http.RoundTripper) *StartupTransport {
	// aborted keeps ctx's values but ends only through abort, which Release stops ctx from calling.
	aborted, abort := context.WithCancelCause(context.WithoutCancel(ctx))
	return &StartupTransport{
		base:          base,
		aborted:       aborted,
		abort:         abort,
		stopFollowing: context.AfterFunc(ctx, func() { abort(context.Cause(ctx)) }),
	}
}

func (t *StartupTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	t.mu.Lock()
	if t.released {
		t.mu.Unlock()
		return t.base.RoundTrip(req)
	}
	if t.aborted.Err() != nil {
		t.mu.Unlock()
		return nil, context.Cause(t.aborted)
	}
	t.inflight.Add(1)
	t.mu.Unlock()

	ctx, cancel := context.WithCancelCause(req.Context())
	stop := context.AfterFunc(t.aborted, func() { cancel(context.Cause(t.aborted)) })
	end := sync.OnceFunc(func() {
		stop()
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

// Abort ends the attempt's requests once the attempt has failed, and returns when none is in
// flight: the attempt may have stopped waiting for a token refresh, which must not keep running
// while the process exits, after the server may have rotated the refresh token. A request
// started later fails.
func (t *StartupTransport) Abort() {
	t.mu.Lock()
	t.abort(nil)
	t.mu.Unlock()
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
