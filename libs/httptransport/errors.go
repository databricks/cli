package httptransport

import (
	"errors"
	"io"
	"net"
	"strings"
)

// IsStreamError reports whether err is an HTTP/2 stream reset, e.g.
// "stream error: stream ID 1; INTERNAL_ERROR; received from peer". It may come
// before the response or while reading the body. net/http bundles its http2
// types unexported, so the message of http2StreamError is the only signal.
func IsStreamError(err error) bool {
	return err != nil && strings.Contains(err.Error(), "stream error: stream ID ")
}

// IsClosedConnection reports whether the connection closed or was reset, or
// its HTTP/2 stream was reset or aborted, before the whole response arrived.
// The SDK client retries a reset only before the response starts, and returns
// a failed body read as is.
func IsClosedConnection(err error) bool {
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || IsStreamError(err) || isHTTP2ConnectionClosed(err) {
		return true
	}
	opErr, ok := errors.AsType[*net.OpError](err)
	return ok && opErr.Op == "read"
}

// isHTTP2ConnectionClosed reports whether net/http's HTTP/2 transport aborted a
// stream because the connection closed: the health check gave up on a silent
// connection, or the server sent GOAWAY and then closed it. net/http exports
// neither error, so the message is the only signal, as for IsStreamError.
func isHTTP2ConnectionClosed(err error) bool {
	return err != nil && (strings.Contains(err.Error(), "http2: client connection lost") ||
		strings.Contains(err.Error(), "http2: server sent GOAWAY and closed the connection"))
}
