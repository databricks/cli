package client

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/ssh/proxy"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/gorilla/websocket"
)

// ProxyStartupRetryBudget bounds how long a ProxyCommand child keeps retrying its startup while
// the network is unreachable. Cursor's Remote-SSH gives the SSH handshake 120 s; stopping 20 s
// earlier leaves time for the rest of the startup and the handshake once the network is back,
// and lets the process exit with its own error rather than being killed.
const ProxyStartupRetryBudget = 100 * time.Second

// Vars so tests can shorten them.
var (
	offlineRetryInitialBackoff = time.Second
	offlineRetryMaxBackoff     = 5 * time.Second
)

// ProxyConnectError reports that an HTTP(S) proxy answered CONNECT with an error status.
// net/http and gorilla's websocket dialer report such an answer as an untyped error that carries
// only the status text, so the transports that need the status set [reportProxyConnectStatus],
// and the tunnel's websocket is dialed with [dialWebsocket].
type ProxyConnectError struct {
	StatusCode int
	// Status is the status line, e.g. "502 Bad Gateway".
	Status string
}

func (e *ProxyConnectError) Error() string {
	return "proxy CONNECT failed: " + e.Status
}

// reportProxyConnectStatus makes t fail a request with a *ProxyConnectError when a proxy answers
// its CONNECT with anything but 200, the only status net/http accepts.
func reportProxyConnectStatus(t *http.Transport) {
	t.OnProxyConnectResponse = func(_ context.Context, _ *url.URL, _ *http.Request, resp *http.Response) error {
		if resp.StatusCode == http.StatusOK {
			return nil
		}
		return &ProxyConnectError{StatusCode: resp.StatusCode, Status: resp.Status}
	}
}

// proxyModeTransport is the SDK's default transport with the HTTP/2 health check of
// [httptransport.HealthChecked] and [reportProxyConnectStatus] set.
type proxyModeTransport struct {
	transport func() *http.Transport
}

// NewProxyModeTransport returns the HTTP transport for the workspace client of a ProxyCommand
// child, which its U2M auth also uses for the OAuth requests, so that [RetryWhileOffline] can tell a proxy whose upstream is unreachable from one that
// refuses the request. Set it on cfg before cfg is resolved. The SDK ignores skip_verify for a
// transport set on the config, so the transport reads it from cfg when it is first used, which is
// after the config's attributes are loaded.
func NewProxyModeTransport(cfg *config.Config) http.RoundTripper {
	return proxyModeTransport{transport: sync.OnceValue(func() *http.Transport {
		t := httptransport.NewHealthChecked(cfg.InsecureSkipVerify)
		reportProxyConnectStatus(t)
		return t
	})}
}

func (t proxyModeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return t.transport().RoundTrip(req)
}

// isOffline reports whether err means the request never reached the workspace because the
// network is unreachable: a failed DNS lookup, a failed dial, either to the host itself or to a
// configured HTTP(S) proxy, or a proxy that answered CONNECT with a status saying it cannot reach
// the host. Such a request was never sent, so retrying it is safe even for a step that writes. A
// failure after the connection was made (a read, a write, a TLS error, an HTTP status) is not
// offline, and neither is a proxy that refuses the request (407, 403 and other statuses).
//
// Only the transports that set [reportProxyConnectStatus] and [dialWebsocket] report a proxy's
// CONNECT status. A request sent with another transport reports it untyped, which is not offline.
func isOffline(err error) bool {
	if proxyErr, ok := errors.AsType[*ProxyConnectError](err); ok {
		switch proxyErr.StatusCode {
		case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
			return true
		default:
			return false
		}
	}
	if _, ok := errors.AsType[*net.DNSError](err); ok {
		return true
	}
	opErr, ok := errors.AsType[*net.OpError](err)
	if !ok {
		return false
	}
	switch opErr.Op {
	case "dial":
		return true
	case "proxyconnect":
		// errors.AsType stops at the outer proxyconnect error, so look at what it wraps: a
		// proxy that could not be dialed is offline, a TLS failure talking to it is not.
		return isOffline(opErr.Err)
	default:
		return false
	}
}

// RetryWhileOffline runs step, and runs it again with backoff while it fails because the network
// is unreachable, until deadline. The first attempt gets ctx, so a step that is slow for reasons
// other than the network (waiting for a cluster to start, uploading binaries) runs as long as it
// would without the retries, and so does a step that first runs after the deadline. Each retry
// gets a context that expires at deadline, so a request that hangs while the network is down
// cannot outlast the budget. That context is only for the retry: a step must not keep it past
// its return. A zero deadline runs step once with ctx. Once the deadline passes, the last error
// is returned unchanged.
func RetryWhileOffline(ctx context.Context, deadline time.Time, step func(context.Context) error) error {
	err := step(ctx)
	if deadline.IsZero() {
		return err
	}
	backoff := offlineRetryInitialBackoff
	for {
		if err == nil || !isOffline(err) || ctx.Err() != nil {
			return err
		}
		wait := min(backoff, time.Until(deadline))
		if wait <= 0 {
			return err
		}
		log.Warnf(ctx, "The network is unreachable, retrying in %s: %v", wait, err)
		select {
		case <-ctx.Done():
			return err
		case <-time.After(wait): //nolint:forbidigo // waits for the local network to come back, against a wall-clock deadline
		}
		backoff = min(2*backoff, offlineRetryMaxBackoff)
		err = runRetry(ctx, deadline, step)
	}
}

func runRetry(ctx context.Context, deadline time.Time, step func(context.Context) error) error {
	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	return step(ctx)
}

// retryInitialDialWhileOffline wraps dial so that the session's initial websocket dial is retried
// while the network is unreachable, until deadline. Reattach dials are passed through: the resume
// protocol has its own retry loop and budget. The only other dial, the auth handover, first runs
// after HandoverTimeout, long past the deadline, so it still gets a single attempt with the
// caller's context.
func retryInitialDialWhileOffline(deadline time.Time, dial func(context.Context, proxy.DialRequest) (*websocket.Conn, error)) func(context.Context, proxy.DialRequest) (*websocket.Conn, error) {
	return func(ctx context.Context, req proxy.DialRequest) (*websocket.Conn, error) {
		if req.Reattach {
			return dial(ctx, req)
		}
		var conn *websocket.Conn
		// The dial's context only bounds the handshake: the established connection does not
		// depend on it.
		err := RetryWhileOffline(ctx, deadline, func(ctx context.Context) error {
			var err error
			conn, err = dial(ctx, req)
			return err
		})
		return conn, err
	}
}
