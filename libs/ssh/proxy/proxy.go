package proxy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"sync"
	"sync/atomic"
	"time"
	"uuid"

	"github.com/databricks/cli/libs/log"
	"github.com/gorilla/websocket"
	"golang.org/x/sync/errgroup"
)

// Sentinels for how a proxy session ended, so callers can attribute it for telemetry without
// matching on error text. Joined onto the error at the site that detected it.
var (
	// ErrConnectFailed marks a failure to establish the initial proxy websocket.
	ErrConnectFailed = errors.New("proxy websocket could not be established")
	// ErrWebsocketDropped marks an established proxy websocket that stopped carrying traffic.
	ErrWebsocketDropped = errors.New("proxy websocket dropped")
	// ErrHandoverFailed marks a handover that ended the session. A handover that only failed
	// to dial its replacement does not end the session and is not reported with this.
	ErrHandoverFailed = errors.New("proxy handover failed")
	// ErrReattachRejected marks a permanent rejection, such as an expired session.
	ErrReattachRejected = errors.New("the server rejected session reattachment")
)

// ResumeProtocolVersion requires flow control and explicit session completion.
// Version 1 could terminate a healthy session when its replay window filled.
const ResumeProtocolVersion = 2

const ResumeVersionParameter = "resume_version"

// NodeQueryParameter names the node of a multi-node AI Runtime session an /ssh request is for.
// Absent means node 0.
const NodeQueryParameter = "node"

var (
	errProxyEOF             = errors.New("proxy EOF error")
	errSendingLoopStopped   = errors.New("sending loop stopped")
	errReceivingLoopStopped = errors.New("receiving loop stopped")
	// Marks a handover that failed while opening its replacement connection, before any
	// connection state changed. The current connection is still the one both proxy loops
	// use, so the session can carry on with it instead of ending.
	errHandoverDialFailed = errors.New("handover dial failed")
	// Marks a write that failed on a resumable connection. The payload is already buffered for
	// replay, so the sending loop treats it as a pause rather than the end of the session.
	errSendFailedResumable = errors.New("send failed on a resumable connection")
)

// proxyResumeGrace outlasts the client's retry budget so the server does not reap
// a session while its client is still trying to reconnect.
const proxyResumeGrace = 90 * time.Second

const (
	// Same as gorilla/websocket default read/write buffer sizes. Bigger payloads will be split into multiple ws frames.
	proxyBufferSize = 4 * 1024
	// Timeout for the full handover process, when initiated by the client.
	proxyHandoverInitTimeout = 30 * time.Second
	// Timeout for the handover process, when accepted by the server.
	proxyHandoverAcceptTimeout = 25 * time.Second
	// Bounds how long a keepalive ping may hold the websocket's write lock. A stalled or half-open
	// connection parks a write until the kernel gives up retransmitting (~15 minutes with Linux
	// defaults), and close() and the sending loop need that same lock, so the ping caps its wait.
	proxyPingWriteTimeout = 5 * time.Second

	// How long the client keeps trying to reattach to its session after the connection drops.
	// It has to stay clear of ssh's own ceiling: ServerAliveInterval 30 (see
	// sshconfig.ServerAliveIntervalSeconds) times OpenSSH's default ServerAliveCountMax of 3
	// means ssh gives up on an unresponsive tunnel after about 90 seconds, and a resume that
	// outlasts that repairs a session ssh has already abandoned.
	proxyResumeBudget = 60 * time.Second
	// Backoff between resume dials. The first attempt is immediate: a reset often clears at once.
	proxyResumeRetryBackoff = 2 * time.Second
	// Bounds the wait for the peer's first frame on a reattached connection, which carries the
	// offset to replay from. The connection is new, but the peer may be wedged.
	proxyResumeHandshakeTimeout = 10 * time.Second
	// Cap on unacknowledged payload held for replay, per direction. At 120 ms RTT,
	// an 8 MiB window sustains over 500 Mbit/s before backpressure pauses the source.
	proxyResumeBufferLimit = 8 << 20
	// How much payload may be delivered before we tell the peer about it, so it can release
	// its replay buffer. Small enough to keep the window far below proxyResumeBufferLimit.
	proxyAckThreshold = 64 << 10
	// Acknowledge the tail of an idle stream, including the final bytes before EOF.
	proxyAckInterval       = 100 * time.Millisecond
	proxyCloseWriteTimeout = time.Second
	proxySessionFinished   = "finished"
)

// proxyEOFDrainTimeout bounds how long the source's EOF waits for the peer to acknowledge the tail
// of the stream. A peer whose own receiving loop is wedged reads without ever acknowledging, and
// waiting for it indefinitely outlives the ssh client that spawned us - on the server side it also
// pins sshd and a client slot, which is what keeps the compute alive. The tail is at most one
// replay window and acknowledgments are sent every proxyAckInterval, so this only expires when the
// peer has genuinely stopped delivering. Long enough to cover a reattach that lands right at EOF.
// A var so tests can shorten it.
var proxyEOFDrainTimeout = proxyResumeGrace

// resumeState is the per-connection bookkeeping a resumable transport needs. It is nil unless
// both ends negotiated resume, in which case the proxy behaves exactly as it did before.
type resumeState struct {
	// Outgoing payload that may still have to be replayed.
	sendBuf *sendBuffer
	// Total payload bytes received from the peer and written to sshd's stdin on the server or
	// stdout on the client. The peer replays from this offset, so it only advances after a
	// successful write.
	delivered atomic.Int64
	// The delivered count we last told the peer about, so an ack is only sent once the number
	// has actually moved.
	acked atomic.Int64
	// Coalesces acknowledgments so the receiving loop never waits for a write lock.
	ackNeeded chan struct{}
	// Protected by handoverMutex. Written before any new payload on a replacement
	// socket, after the receiving loop is free to drain the peer's replay.
	replay []byte
	// Carries the replacement connection to a parked receiving loop. Only the server uses it:
	// it cannot dial, so it waits here for the client's inbound reattach request. Buffered so a
	// client that reattaches before this side has noticed the drop is picked up rather than missed.
	resumed chan *websocket.Conn
	// Signaled by the receiving loop once it has stopped delivering, so a reattach can report a
	// delivered count that cannot move under it. Server side only, and buffered for the same
	// reason as resumed.
	parked chan struct{}
	// Throttles the sending loop while a reattach is in progress.
	gate sendGate
	// Serializes inbound reattach attempts, including retiring the old socket.
	reattachMu sync.Mutex
	// How many times the connection has dropped, so the exit path can tell a tunnel that kept
	// dropping apart from an SSH server that never answered. The two need different messages.
	drops atomic.Int64
	// Closed when the session stops, so an HTTP handler cannot revive it.
	done  chan struct{}
	grace time.Duration
}

func newResumeState() *resumeState {
	return &resumeState{
		sendBuf:   newSendBuffer(proxyResumeBufferLimit),
		ackNeeded: make(chan struct{}, 1),
		resumed:   make(chan *websocket.Conn, 1),
		parked:    make(chan struct{}, 1),
		done:      make(chan struct{}),
		grace:     proxyResumeGrace,
	}
}

// handoverCoordination holds the context and channels used to coordinate a single handover operation
// between the receiving loop and the handover initiator (initiateHandover or acceptHandover).
type handoverCoordination struct {
	// Context with timeout for the entire handover operation.
	// Shared between the handover initiator and the receiving loop.
	ctx context.Context
	// Used by the receiving loop to signal about the closure of the current connection to the handover initiator.
	// After signaling, the receiving loop will block until connSwapped channel is signaled.
	connClosed chan error
	// Used by the handover initiator to signal the receiving loop that it's safe to start reading from the new connection.
	connSwapped chan struct{}
}

func (c *handoverCoordination) signalConnectionClosed(err error) error {
	select {
	case c.connClosed <- err:
		return err
	case <-c.ctx.Done():
		return c.ctx.Err()
	}
}

func (c *handoverCoordination) waitForConnectionToClose() error {
	select {
	case err := <-c.connClosed:
		return err
	case <-c.ctx.Done():
		return c.ctx.Err()
	}
}

func (c *handoverCoordination) signalConnectionSwapped() error {
	select {
	case c.connSwapped <- struct{}{}:
		return nil
	case <-c.ctx.Done():
		return c.ctx.Err()
	}
}

func (c *handoverCoordination) waitForConnectionToSwap() error {
	select {
	case <-c.connSwapped:
		return nil
	case <-c.ctx.Done():
		return c.ctx.Err()
	}
}

// proxyConnection is the main struct that manages the websocket connection and the handover process.
// It works both on the client and the server side (see internal/client and internal/server packages).
// It has 3 goroutines:
// - Sending loop: reads from src and sends to the current connection.
// - Receiving loop: reads from the current connection and writes to dst.
// - Main: starts the other two (start method) and initiates or accepts handover (initiateHandover or acceptHandover).
type proxyConnection struct {
	// Each connection has a unique ID.
	connID string
	// Function to create a new websocket connection. Tests can override this to use a test websocket connection.
	createWebsocketConnection createWebsocketConnectionFunc
	// Atomic that keeps the currently active connection.
	// Can be swapped during handover.
	conn atomic.Pointer[websocket.Conn]
	// Prevents multiple handover processes from running concurrently.
	// Blocks proxying any outgoing messages during the entire handover in the sending loop.
	handoverMutex sync.Mutex
	// Atomic that holds the current handover coordination channels, or nil if no handover is in progress.
	handoverState atomic.Pointer[handoverCoordination]
	// Channel that is closed when the initial connection is established (or failed).
	// Prevents race conditions where handover is accepted before the initial connection is ready.
	ready chan struct{}
	// Byte accounting for reattaching to this session after an unexpected disconnect, or nil
	// when resume was not negotiated. Immutable after construction.
	resume *resumeState
}

// DialRequest describes the connection a client is asking the server for.
type DialRequest struct {
	// Identifies the session. A server that already has a connection under this ID treats the
	// dial as a handover or a reattach rather than a new session.
	ConnID string
	// Whether this client speaks the resume protocol. When set, the dial carries the delivered
	// offset below, and that parameter's presence is how the server learns it must buffer its
	// own output for replay too.
	ResumeCapable bool
	// How many payload bytes this side has written to its destination. Sent on every dial, not
	// just a reattach, so the offset is always current when a drop does happen.
	Delivered int64
	// Asks the server to reattach this connection to an existing session whose previous
	// connection dropped, and to replay what was lost. Stated explicitly rather than inferred
	// from the server's own view of the connection, because the client often notices the drop
	// first and would otherwise race the server into treating a reattach as a handover.
	Reattach bool
}

type createWebsocketConnectionFunc func(ctx context.Context, req DialRequest) (*websocket.Conn, error)

func newProxyConnection(createConn createWebsocketConnectionFunc) *proxyConnection {
	return &proxyConnection{
		connID:                    uuid.New().String(),
		createWebsocketConnection: createConn,
		ready:                     make(chan struct{}),
	}
}

// newResumableProxyConnection is newProxyConnection with the byte accounting that lets the
// session survive an unexpected disconnect. Both ends must agree: a server that does not speak
// the protocol tears the session down on the first dropped connection regardless, and a client
// must not attempt a resume against one (it would replay into a freshly spawned sshd).
func newResumableProxyConnection(createConn createWebsocketConnectionFunc) *proxyConnection {
	pc := newProxyConnection(createConn)
	pc.resume = newResumeState()
	return pc
}

// resumable reports whether this connection can reattach to its session after a drop.
func (pc *proxyConnection) resumable() bool {
	return pc.resume != nil
}

// droppedConnections reports how many times this session's connection has dropped.
func (pc *proxyConnection) droppedConnections() int64 {
	if !pc.resumable() {
		return 0
	}
	return pc.resume.drops.Load()
}

func (pc *proxyConnection) start(ctx context.Context, src io.ReadCloser, dst io.Writer) error {
	g, gCtx := errgroup.WithContext(ctx)
	var finished atomic.Bool
	if pc.resumable() {
		g.Go(func() error {
			pc.runAckLoop(gCtx)
			return nil
		})
	}
	g.Go(func() error {
		err := pc.runSendingLoop(gCtx, src)
		if errors.Is(err, errProxyEOF) {
			finished.Store(true)
		}
		// Always return a non nil error to cancel the errgroup context
		return errors.Join(err, errSendingLoopStopped)
	})
	g.Go(func() error {
		err := pc.runReceivingLoop(gCtx, dst)
		if errors.Is(err, errProxyEOF) {
			finished.Store(true)
		}
		// Always return a non nil error to cancel the errgroup context
		return errors.Join(err, errReceivingLoopStopped)
	})
	g.Go(func() error {
		// Wait for the context to be canceled. There can be multiple reasons:
		// - Sending loop finished (e.g. EOF from source)
		// - Receiving loop finished (e.g. connection closed)
		// - Parent context canceled
		// Both loops can still be stuck on conn.ReadMessage or src.Read and won't notice context cancellation,
		// so we close the connection and the source (sshd stdout pipe or ssh client stdio) to unblock them.
		<-gCtx.Done()
		if pc.resumable() {
			close(pc.resume.done)
		}
		var closeErr error
		if finished.Load() || ctx.Err() != nil {
			closeErr = pc.close()
		}
		// Cleanup can win the errgroup's first-error race with the I/O loops.
		// Preserve parent cancellation even when the close control frame fails.
		return errors.Join(ctx.Err(), closeErr, pc.closeConnection(), pc.closeSource(src))
	})
	err := g.Wait()
	if err == nil || isNormalClosure(err) {
		return nil
	}
	return err
}

func (pc *proxyConnection) connect(ctx context.Context) error {
	defer close(pc.ready)
	// Nothing has been delivered yet, so the initial dial reports offset zero. Sending it at all
	// is what tells a resume-capable server that this client speaks the protocol.
	conn, err := pc.createWebsocketConnection(ctx, DialRequest{ConnID: pc.connID, ResumeCapable: pc.resumable()})
	if err != nil {
		return err
	}
	pc.conn.Store(conn)
	return nil
}

func (pc *proxyConnection) accept(w http.ResponseWriter, r *http.Request) error {
	defer close(pc.ready)
	conn, err := pc.acceptWebsocketConnection(w, r)
	if err != nil {
		return err
	}
	pc.conn.Store(conn)
	return nil
}

func (pc *proxyConnection) acceptWebsocketConnection(w http.ResponseWriter, r *http.Request) (*websocket.Conn, error) {
	upgrader := websocket.Upgrader{}
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to upgrade to websockets: %w", err)
	}
	return conn, nil
}

func (pc *proxyConnection) runSendingLoop(ctx context.Context, src io.Reader) error {
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		b := make([]byte, proxyBufferSize)
		n, readErr := src.Read(b)
		if n > 0 {
			// Wait out any reattach in progress, so a connection that is down does not fill the
			// whole replay window before it comes back. src stays blocked on the OS side
			// meanwhile, which is the backpressure we want.
			if pc.resumable() {
				if err := pc.resume.gate.wait(ctx); err != nil {
					return err
				}
				if err := pc.resume.sendBuf.waitForSpace(ctx, n); err != nil {
					return err
				}
			}
			// This will block during handover - we stop sending anything except the close message.
			// Meanwhile the "src" (sshd server stdout or ssh client stdin) will be buffered/blocked on the OS side until we start reading from it again.
			err := pc.sendMessage(websocket.BinaryMessage, b[:n])
			switch {
			case err != nil && ctx.Err() != nil:
				// The teardown, not a drop: start closes the connection to unblock the loops
				// once the context is done. Checked first so neither the drop error nor the
				// reattach log fires for our own teardown.
				log.Debugf(ctx, "Send failed after the session was canceled: %v", err)
				return ctx.Err()
			case errors.Is(err, errSendFailedResumable):
				// Buffered for replay, and sendMessage has closed the connection so the
				// receiving loop starts the reattach. Carry on reading src: its bytes accumulate
				// in the replay buffer, and the gate above holds the next write until the
				// connection is back. Falls through to readErr rather than continuing the loop,
				// so a read that returned data together with an error still reports it.
				log.Debugf(ctx, "Send failed on a resumable connection, waiting for the reattach: %v", err)
			case err != nil:
				return errors.Join(ErrWebsocketDropped, fmt.Errorf("failed to send message: %w", err))
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				if pc.resumable() {
					// EOF may accompany the last payload of a failed write. Keep the session alive
					// until replay delivers and acknowledges those bytes - but only for
					// proxyEOFDrainTimeout: a peer that reads without ever acknowledging would
					// otherwise hold the session open forever, long after the ssh client that
					// spawned us is gone. Our own cancellation still ends it immediately.
					drainCtx, cancel := context.WithTimeout(ctx, proxyEOFDrainTimeout)
					err := pc.resume.sendBuf.waitForSpace(drainCtx, proxyResumeBufferLimit)
					cancel()
					if err != nil && ctx.Err() != nil {
						return ctx.Err()
					}
					if err != nil {
						log.Warnf(ctx, "The peer never acknowledged the last bytes of the session: %v", err)
					}
				}
				return errors.Join(errProxyEOF, readErr)
			} else {
				if ctx.Err() != nil {
					// start closes src to unblock this read once the session ends, so the read
					// error is our own doing. Report the cancellation, the way the receiving loop
					// does, or it can win start's first-error race and fail a clean exit.
					log.Debugf(ctx, "Source read failed after the session was canceled: %v", readErr)
					return ctx.Err()
				}
				return fmt.Errorf("failed to read from source: %w", readErr)
			}
		}
	}
}

func (pc *proxyConnection) sendMessage(mt int, data []byte) error {
	pc.handoverMutex.Lock()
	defer pc.handoverMutex.Unlock()
	// Record the payload before writing it, and under the same lock a resume swaps the
	// connection with: that way the buffer always holds every byte the peer may still be
	// missing, and a resume can never replay a range the sending loop is still appending to.
	if pc.resumable() && mt == websocket.BinaryMessage {
		if err := pc.resume.sendBuf.append(data); err != nil {
			return err
		}
	}
	conn := pc.conn.Load()
	var err error
	if pc.resumable() && len(pc.resume.replay) > 0 {
		err = conn.WriteMessage(websocket.BinaryMessage, pc.resume.replay)
		if err == nil {
			pc.resume.replay = nil
		}
	}
	if err == nil {
		err = conn.WriteMessage(mt, data)
	}
	if err != nil && pc.resumable() {
		// This failure costs no data whatever the message type: a binary payload was buffered
		// above, and control/ack messages are regenerated after the resume. gorilla latches a
		// permanent write error after any failed write, so this connection can never send again -
		// close it to fail the receiving loop's read now and drive the reattach, rather than let
		// the sending loop fill the whole window first. This must cover a failed ack (a text
		// control frame) too, not only a binary payload: when traffic is one-way from the server
		// the receiving side never writes a binary frame, so a poisoned connection would otherwise
		// only ever surface as a failed ack. Left as a bare log, the read loop kept running while
		// the peer stopped getting acks, its replay buffer filled to the limit, and the session
		// ended instead of reattaching. A failed close message reaches here only during teardown,
		// where closing the connection is what happens next anyway.
		conn.Close()
		return errors.Join(errSendFailedResumable, err)
	}
	return err
}

// sendControlMessage tells the peer how much payload we have written to our destination, so it
// can release that much of its replay buffer.
func (pc *proxyConnection) sendControlMessage(delivered int64) error {
	payload, err := json.Marshal(controlMessage{Delivered: delivered})
	if err != nil {
		return err
	}
	return pc.sendMessage(websocket.TextMessage, payload)
}

// ackDelivered queues an acknowledgment without blocking reads. A synchronous
// write here deadlocks with a handover waiting for this loop to read a close frame.
func (pc *proxyConnection) ackDelivered() {
	delivered := pc.resume.delivered.Load()
	if delivered-pc.resume.acked.Load() < proxyAckThreshold {
		return
	}
	pc.requestAck()
}

// requestAck coalesces wakeups; the writer reads the latest delivered count.
func (pc *proxyConnection) requestAck() {
	select {
	case pc.resume.ackNeeded <- struct{}{}:
	default:
	}
}

// runAckLoop keeps acknowledgment writes independent of payload reads and source
// backpressure. A failed write closes the socket and lets the receiver reattach.
func (pc *proxyConnection) runAckLoop(ctx context.Context) {
	ticker := time.NewTicker(proxyAckInterval) //nolint:forbidigo // ack cadence for a live connection
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if pc.resume.delivered.Load() == pc.resume.acked.Load() {
				continue
			}
		case <-pc.resume.ackNeeded:
		}
		delivered := pc.resume.delivered.Load()
		if err := pc.sendControlMessage(delivered); err != nil {
			log.Debugf(ctx, "Failed to acknowledge %d delivered bytes: %v", delivered, err)
			continue
		}
		pc.resume.acked.Store(delivered)
	}
}

// sendPing writes a keepalive ping on the current connection. Unlike sendMessage it takes neither
// the handover mutex nor an unbounded wait: gorilla permits WriteControl concurrently with the data
// writes, and its deadline bounds how long a stalled socket holds the connection's write lock, which
// close() and the sending loop also need.
func (pc *proxyConnection) sendPing() error {
	conn := pc.conn.Load()
	err := conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(proxyPingWriteTimeout))
	if err != nil && pc.resumable() {
		conn.Close()
	}
	return err
}

func (pc *proxyConnection) runReceivingLoop(ctx context.Context, dst io.Writer) error {
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		conn := pc.conn.Load()
		mt, data, err := conn.ReadMessage()
		if err != nil {
			// A normal closure completes handover. An interrupted handover needs
			// reattachment to recover bytes the close-frame exchange did not drain.
			if handover := pc.handoverState.Load(); handover != nil {
				var closeConnSignal error
				switch {
				case websocket.IsCloseError(err, websocket.CloseNormalClosure):
					// A normal close ends the old connection cleanly, usually as the peer's side of
					// the handover. Complete the swap even when the session is ending: teardown then
					// closes the replacement connection gracefully, and a resumable peer does not
					// wait for a reattach.
				case ctx.Err() != nil:
					// The session is ending and teardown closed the connection under the handover
					// (see the ctx.Err() check below). Pass the cancellation on, so the handover
					// initiator does not report a failed handover for an ordinary exit.
					closeConnSignal = ctx.Err()
				default:
					closeConnSignal = errors.Join(ErrWebsocketDropped, fmt.Errorf("failed to read from websocket during handover: %w", err))
				}
				// Signal the current connection is closed to the handover initiator (initiateHandover or acceptHandover).
				handoverErr := handover.signalConnectionClosed(closeConnSignal)
				// Wait for the handover initiator to swap the connection.
				// While we wait for the handover to complete, the new connection might be getting incoming messages.
				// They will be buffered by the TCP stack and will be read by us after the handover is complete.
				if handoverErr == nil {
					handoverErr = handover.waitForConnectionToSwap()
				}
				// Continue with the receiving loop, pc.conn is now the new connection.
				if handoverErr == nil {
					continue
				}
				if !pc.resumable() {
					return handoverErr
				}
			}
			closeErr, closed := errors.AsType[*websocket.CloseError](err)
			finished := closed && closeErr.Code == websocket.CloseNormalClosure && closeErr.Text == proxySessionFinished
			if finished || (!pc.resumable() && (errors.Is(err, io.EOF) || websocket.IsCloseError(err, websocket.CloseNormalClosure))) {
				return errors.Join(errProxyEOF, err)
			}
			// A read that fails once our own context is canceled is the teardown, not a drop:
			// start's context watcher closes the connection to unblock this very read, and
			// only after the context is done, so cancellation is always visible here first.
			// Neither branch below fits - a reattach would warn the user about a drop on every
			// clean exit and could not succeed anyway (its redial budget comes from this same
			// context), and ErrWebsocketDropped would bill an ordinary exit to a tunnel failure.
			if ctx.Err() != nil {
				return ctx.Err()
			}
			// An unexpected drop. With resume negotiated the session state on both ends
			// outlives the connection, so reattach instead of ending the session.
			if pc.resumable() {
				conn.Close()
				pc.resume.drops.Add(1)
				if resumeErr := pc.reattach(ctx); resumeErr != nil {
					return errors.Join(ErrWebsocketDropped, fmt.Errorf("failed to reattach after the connection dropped: %w", resumeErr))
				}
				continue
			}
			return errors.Join(ErrWebsocketDropped, fmt.Errorf("failed to read from websocket: %w", err))
		}

		if mt == websocket.TextMessage && pc.resumable() {
			var msg controlMessage
			if err := json.Unmarshal(data, &msg); err != nil {
				return fmt.Errorf("failed to decode control message: %w", err)
			}
			pc.resume.sendBuf.ack(msg.Delivered)
			continue
		}
		if mt != websocket.BinaryMessage {
			return errors.New("received non-binary websocket message")
		}
		n, err := dst.Write(data)
		if err != nil {
			return fmt.Errorf("failed to copy to writer: %w", err)
		}
		if n != len(data) {
			return fmt.Errorf("failed to copy to writer: %w", io.ErrShortWrite)
		}
		if pc.resumable() {
			// Only count what actually reached the destination: this is the offset the peer
			// replays from, so counting an unwritten byte would silently lose it.
			pc.resume.delivered.Add(int64(len(data)))
			pc.ackDelivered()
		}
	}
}

func (pc *proxyConnection) close() error {
	// Keep in mind that pc.sendMessage blocks during handover
	reason := ""
	if pc.resumable() {
		reason = proxySessionFinished
	}
	// WriteControl can run alongside a blocked data write or handover.
	err := pc.conn.Load().WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, reason), time.Now().Add(proxyCloseWriteTimeout))
	if err != nil {
		if isNormalClosure(err) || errors.Is(err, websocket.ErrCloseSent) {
			return nil
		} else {
			return fmt.Errorf("failed to send close message: %w", err)
		}
	}
	return nil
}

// closeConnection closes the underlying websocket. The close message pc.close sends only ends the
// session if the peer is still there to react to it by closing the connection, and it does not even
// go out once a failed write has put the connection into gorilla's permanent write-error state (one
// timed-out keepalive ping is enough). Without this the receiving loop stays blocked in ReadMessage
// and the session hangs instead of exiting.
func (pc *proxyConnection) closeConnection() error {
	err := pc.conn.Load().Close()
	if errors.Is(err, net.ErrClosed) {
		return nil
	}
	return err
}

func (pc *proxyConnection) closeSource(src io.ReadCloser) error {
	err := src.Close()
	if err != nil && (errors.Is(err, os.ErrClosed) || errors.Is(err, io.ErrClosedPipe)) {
		return nil
	}
	return err
}

func (pc *proxyConnection) initiateHandover(ctx context.Context) error {
	// Blocks proxying any outgoing messages during the entire handover
	pc.handoverMutex.Lock()
	defer pc.handoverMutex.Unlock()

	handoverCtx, cancel := context.WithTimeout(ctx, proxyHandoverInitTimeout)
	defer cancel()
	handoverState := &handoverCoordination{
		ctx:         handoverCtx,
		connClosed:  make(chan error),
		connSwapped: make(chan struct{}),
	}
	// Existence of the handoverState indicates to the receiving loop that we are in the middle of a handover process,
	// and should treat close messages as a signal to finish the handover instead of erroring out.
	pc.handoverState.Store(handoverState)
	defer pc.handoverState.Store(nil)

	// Create a new websocket connection by sending an /ssh?id=<connID> request to the server.
	// When server realizes it's an ID of an existing connection, it will start AcceptHandover process.
	newConn, err := pc.createWebsocketConnection(handoverCtx, DialRequest{
		ConnID:        pc.connID,
		ResumeCapable: pc.resumable(),
		// A handover replaces a connection that still works, so the close-frame barrier keeps
		// the byte stream intact and nothing needs replaying. The offset still travels, so the
		// server keeps buffering for the drop that may come later.
		Delivered: pc.deliveredCount(),
	})
	if err != nil {
		// Nothing has been swapped yet: pc.conn is still live and the receiving loop is still
		// reading it. Tag the error so the caller can keep the session on it - see
		// errHandoverDialFailed. Retrying the dial here instead would be unsafe: a dial can
		// fail after the server already accepted it and began its side of the handover, and a
		// second dial would then race the first one's acceptHandover for the same connection.
		return errors.Join(errHandoverDialFailed, fmt.Errorf("failed to create new websocket connection: %w", err))
	}

	// Wait for the server to close the old connection
	// (it does so when it receives an /ssh request with known connection ID and starts AcceptHandover process).
	// Receiving loop will signal about closed connection to the coord.connClosed channel.
	if err := handoverState.waitForConnectionToClose(); err != nil {
		pc.conn.Load().Close()
		newConn.Close()
		return err
	}

	pc.conn.Store(newConn)

	// Let the receiving loop know that the current connection is swapped and it's safe to start reading from it.
	if err := handoverState.signalConnectionSwapped(); err != nil {
		newConn.Close()
		return err
	}
	return nil
}

func (pc *proxyConnection) acceptHandover(ctx context.Context, w http.ResponseWriter, r *http.Request) error {
	// Blocks proxying any outgoing messages during the entire handover
	pc.handoverMutex.Lock()
	defer pc.handoverMutex.Unlock()

	// Wait for the initial connection to be ready
	select {
	case <-pc.ready:
	case <-ctx.Done():
		return ctx.Err()
	}

	handoverCtx, cancel := context.WithTimeout(ctx, proxyHandoverAcceptTimeout)
	defer cancel()
	handoverState := &handoverCoordination{
		ctx:         handoverCtx,
		connClosed:  make(chan error),
		connSwapped: make(chan struct{}),
	}
	// Existence of the handoverState indicates to the receiving loop that we are in the middle of a handover process,
	// and should treat close messages as a signal to finish the handover instead of erroring out.
	pc.handoverState.Store(handoverState)
	defer pc.handoverState.Store(nil)

	newConn, err := pc.acceptWebsocketConnection(w, r)
	if err != nil {
		return fmt.Errorf("failed to accept new websocket connection: %w", err)
	}

	// Signal the client to complete handover by closing the old connection.
	// Not using pc.sendMessage here, because it's blocked by the handover mutex.
	currentConn := pc.conn.Load()
	if currentConn == nil {
		newConn.Close()
		return errors.New("initial connection not established")
	}
	err = currentConn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, "handover"))
	if err != nil {
		currentConn.Close()
		newConn.Close()
		return fmt.Errorf("failed to send close message to the current connection: %w", err)
	}

	// Wait for the client to acknowledge the closure of the old connection.
	// On the client its done automatically by the websocket library with the default close handler.
	// On the server we then receive a close error in the RunReceivingLoop and signal about it to the coord.connClosed channel.
	if err := handoverState.waitForConnectionToClose(); err != nil {
		currentConn.Close()
		newConn.Close()
		return err
	}

	pc.conn.Store(newConn)

	// Let the receiving loop know that the current connection is swapped and it's safe to start reading from it.
	if err := handoverState.signalConnectionSwapped(); err != nil {
		newConn.Close()
		return err
	}

	return nil
}

func isNormalClosure(err error) bool {
	return websocket.IsCloseError(err, websocket.CloseNormalClosure) || errors.Is(err, errProxyEOF)
}
