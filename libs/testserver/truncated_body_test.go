package testserver_test

import (
	"bufio"
	"net"
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/databricks/cli/libs/testserver"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A client killed mid-upload sends part of the body; a handler that ran on it would store a
// truncated file, such as a remote state that no later deploy can parse.
func TestServerSkipsHandlerForTruncatedBody(t *testing.T) {
	var calls atomic.Int32
	server := testserver.New(t)
	server.Handle("POST", "/upload", func(req testserver.Request) any {
		calls.Add(1)
		return ""
	})

	conn, err := net.Dial("tcp", server.Listener.Addr().String())
	require.NoError(t, err)
	defer conn.Close()
	_, err = conn.Write([]byte("POST /upload HTTP/1.1\r\nHost: test\r\nAuthorization: Bearer dbapi-truncated\r\nContent-Length: 100\r\n\r\n{\"state\":"))
	require.NoError(t, err)
	require.NoError(t, conn.(*net.TCPConn).CloseWrite())

	// The response comes once the server gave up on the body.
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	require.NoError(t, err)
	resp.Body.Close()
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	assert.Equal(t, int32(0), calls.Load())
}
