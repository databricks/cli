package aircmd

import (
	"errors"
	"io"
	"net"
	"strings"

	"github.com/databricks/cli/libs/httptransport"
)

// isClosedConnection reports whether the connection closed or was reset, or its
// HTTP/2 stream was reset or aborted, before the whole response arrived.
//
// TODO: share one function with libs/hostmetadata, whose isClosedConnection this
// copies and extends with the two HTTP/2 closes below.
func isClosedConnection(err error) bool {
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || httptransport.IsStreamError(err) || isHTTP2ConnectionClosed(err) {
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
