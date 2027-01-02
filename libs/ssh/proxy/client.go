package proxy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync/atomic"
	"time"

	"github.com/databricks/cli/libs/log"
	"github.com/gorilla/websocket"
	"golang.org/x/sync/errgroup"
)

// clientHandshakeTimeout bounds how long the client waits for the first byte from the SSH server
// after the proxy websocket is established. A healthy sshd sends its identification string
// immediately (RFC 4253 §4.2), so if nothing arrives the server most likely failed to launch
// sshd — e.g. the cluster's container image has no OpenSSH server. The server can hold the
// websocket open in that state, leaving the proxy loops blocked forever, so we bail out instead
// of letting the ssh client hang until its ConnectTimeout. It is a var so tests can shorten it.
var clientHandshakeTimeout = 30 * time.Second

var errHandshakeTimeout = errors.New("no response from the SSH server: the cluster's container image may be missing an OpenSSH server (sshd) — ensure 'openssh-server' is installed and check the SSH server job run logs")

// firstByteWriter signals (once) the first time any data is written through it, then forwards
// transparently. The client uses it to detect that the SSH server has started responding.
type firstByteWriter struct {
	w         io.Writer
	signaled  atomic.Bool
	firstByte chan struct{}
}

func (f *firstByteWriter) Write(p []byte) (int, error) {
	if len(p) > 0 && f.signaled.CompareAndSwap(false, true) {
		close(f.firstByte)
	}
	return f.w.Write(p)
}

// logPongs wraps a connection factory so every connection it creates — the initial one and each
// one a handover creates — logs the pongs coming back for our keepalive pings. Debug visibility only:
// the receiving loop stays the only judge of whether a connection is alive.
func logPongs(ctx context.Context, createConn createWebsocketConnectionFunc) createWebsocketConnectionFunc {
	return func(connCtx context.Context, req DialRequest) (*websocket.Conn, error) {
		conn, err := createConn(connCtx, req)
		if err != nil {
			return nil, err
		}
		conn.SetPongHandler(func(string) error {
			log.Debugf(ctx, "Received websocket keepalive pong")
			return nil
		})
		return conn, nil
	}
}

// RunClientProxy proxies the SSH byte stream over a websocket to the tunnel server.
//
// resumable turns on the resume protocol, which lets a session survive an unexpected disconnect.
// It must only be set when the server is known to speak it: an older server answers a reattach
// request by starting a fresh sshd, and replaying into that corrupts the SSH stream instead of
// repairing it.
func RunClientProxy(ctx context.Context, src io.ReadCloser, dst io.Writer, requestHandoverTick func() <-chan time.Time, keepaliveInterval time.Duration, resumable bool, createConn createWebsocketConnectionFunc) error {
	newConnection := newProxyConnection
	if resumable {
		newConnection = newResumableProxyConnection
	}
	proxy := newConnection(logPongs(ctx, createConn))
	log.Infof(ctx, "Establishing SSH proxy connection...")
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if err := proxy.connect(ctx); err != nil {
		return errors.Join(ErrConnectFailed, fmt.Errorf("failed to connect to proxy: %w", err))
	}
	defer proxy.close()
	log.Infof(ctx, "SSH proxy connection established")

	wrappedDst := &firstByteWriter{w: dst, firstByte: make(chan struct{})}

	// Run the proxy loops in the background. We don't wait on them directly: if the server holds
	// the websocket open without ever launching sshd, both loops can block forever (the sending
	// loop on os.Stdin, the receiving loop on ReadMessage), so g.Wait would never return.
	done := make(chan error, 1)
	go func() {
		g, gCtx := errgroup.WithContext(ctx)
		g.Go(func() error {
			for {
				select {
				case <-gCtx.Done():
					// Return nil, not gCtx.Err(): this helper loop does not decide the session's
					// outcome, proxy.start does. proxy.start's goroutine below cancels the context
					// (its deferred cancel) before the errgroup records proxy.start's return value,
					// so a gCtx.Err() here can be recorded as the group's first error and mask that
					// real error — which normalizeProxyError would then swallow into a silent nil.
					return nil
				case <-requestHandoverTick():
					if err := proxy.initiateHandover(gCtx); err != nil {
						// A handover that never got past its dial leaves the current connection
						// untouched and still carrying traffic, so ending the session over it
						// would throw away a working tunnel - the failure mode customers see as
						// a drop every handover interval. The next tick tries again. Deferring
						// the auth refresh is safe: the driver proxy authenticates a websocket
						// at upgrade time, so a live connection is not re-checked. Logged at
						// debug because nothing changed for the user, and this would otherwise
						// write into their interactive terminal.
						if errors.Is(err, errHandoverDialFailed) {
							log.Debugf(gCtx, "Could not open a replacement connection for the auth handover, staying on the current one: %v", err)
							continue
						}
						// The session ended during the handover: see the gCtx.Done case above.
						if errors.Is(err, context.Canceled) {
							return nil
						}
						if resumable {
							// The failed handover closes its sockets. The receiving loop
							// reattaches after the handover releases the write lock.
							log.Debugf(gCtx, "Auth handover failed, recovering through session reattachment: %v", err)
							continue
						}
						return errors.Join(ErrHandoverFailed, err)
					}
				}
			}
		})
		g.Go(func() error {
			// Keep the websocket carrying traffic while the SSH session is idle. Both proxy loops
			// are data-driven, so an idle session puts no frames on the connection at all and the
			// server side reaps the stream it then considers dead (websocket close 4000).
			ticker := time.NewTicker(keepaliveInterval) //nolint:forbidigo // keepalive frames for an idle live websocket
			defer ticker.Stop()
			for {
				select {
				case <-gCtx.Done():
					// nil, not gCtx.Err(): see the handover loop above — a helper stopping must
					// not mask proxy.start's error as the errgroup's first error.
					return nil
				case <-ticker.C:
					// A ping that ticks during a handover goes to the connection being replaced and
					// may simply fail. Harmless: a handover establishes a fresh connection, which
					// resets the peer's idle clock anyway, and the next tick uses the new one.
					if err := proxy.sendPing(); err != nil {
						// Not fatal, but not harmless either: gorilla puts the connection into a
						// permanent write-error state after any failed write, so nothing more can
						// be sent on it. Reads are unaffected and may still be delivering output
						// the user is waiting on, so the session is left to end the way it would
						// anyway — the next write fails and the sending loop reports it.
						log.Warnf(gCtx, "Failed to send websocket keepalive ping, the connection can no longer send: %v", err)
					} else {
						// The driver proxy does not return pongs (verified end to end), so this
						// line is the only evidence in a customer's log that pings were flowing.
						log.Debugf(gCtx, "Sent websocket keepalive ping")
					}
				}
			}
		})
		g.Go(func() error {
			// When proxy.start returns (EOF from ssh, or the server closing the connection),
			// cancel so the handover and keepalive goroutines stop too and g.Wait can return.
			defer cancel()
			return proxy.start(gCtx, src, wrappedDst)
		})
		done <- g.Wait()
	}()

	select {
	case err := <-done:
		// Session ended before the handshake even started (e.g. the server closed the connection).
		return normalizeProxyError(err)
	case <-wrappedDst.firstByte:
		// The server is responding; the handshake is underway. Wait for the session to finish.
		return normalizeProxyError(<-done)
	case <-time.After(clientHandshakeTimeout): //nolint:forbidigo // handshake timeout on a live session
		// cancel() (deferred) unblocks what it can; the process exits and reclaims any goroutine
		// still stuck on os.Stdin. ssh then fails fast instead of hanging on its ConnectTimeout.
		if proxy.droppedConnections() > 0 {
			// The tunnel connected and then kept dropping, so sshd is not the suspect: pointing
			// the user at a missing openssh-server here sends them to the wrong place, and bills
			// a network failure to the wrong telemetry category.
			return errors.Join(ErrWebsocketDropped,
				fmt.Errorf("the tunnel connection dropped %d time(s) before the SSH server responded", proxy.droppedConnections()))
		}
		return errHandshakeTimeout
	case <-ctx.Done():
		// proxy.start cancels this context from its own deferred cancel, so it always fires just
		// before g.Wait delivers the session's outcome. Without waiting for that outcome, every
		// session that ends before the SSH server's first byte - a drop during the handshake, a
		// reattach the server refused - is reported as a clean exit: the user sees no reason and
		// telemetry records no category. Bounded so a wedged loop still cannot hang the exit.
		select {
		case err := <-done:
			return normalizeProxyError(err)
		case <-time.After(proxyExitGrace): //nolint:forbidigo // exit grace for a proxy loop that may be wedged
			return nil
		}
	}
}

// proxyExitGrace bounds how long the exit path waits for the session's outcome once the context is
// canceled. The outcome is already in flight by then, so this only matters if a proxy loop is
// wedged, and then reporting nothing beats hanging.
const proxyExitGrace = 5 * time.Second

// normalizeProxyError treats a clean finish or a context cancellation (our own exit signal, or the
// user interrupting) as success; anything else is a real proxy error.
func normalizeProxyError(err error) error {
	if err == nil || errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}
