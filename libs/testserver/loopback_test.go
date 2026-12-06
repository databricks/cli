package testserver_test

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/databricks/cli/libs/testserver"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The client must see the server's close before it can finish reading a response, so the
// client never closes first and its ephemeral port never lands in TIME_WAIT.
func TestServerClosesConnectionFirst(t *testing.T) {
	server := testserver.New(t)
	server.Handle(http.MethodGet, "/ok", func(testserver.Request) any {
		return map[string]bool{"ok": true}
	})

	conn, err := net.Dial("tcp", server.Listener.Addr().String())
	require.NoError(t, err)
	t.Cleanup(func() { conn.Close() })
	// A keep-alive server never closes, so the read below would block until this deadline.
	require.NoError(t, conn.SetDeadline(time.Now().Add(10*time.Second)))

	_, err = io.WriteString(conn, "GET /ok HTTP/1.1\r\nHost: test\r\n\r\n")
	require.NoError(t, err)

	reader := bufio.NewReader(conn)
	resp, err := http.ReadResponse(reader, nil)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, int64(-1), resp.ContentLength)
	assert.Empty(t, resp.TransferEncoding)
	assert.True(t, resp.Close)
	assert.Equal(t, "application/json", resp.Header.Get("Content-Type"))

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.JSONEq(t, `{"ok":true}`, string(body))

	// The body ended at the server's close, so the connection has nothing more to read.
	_, err = reader.ReadByte()
	assert.ErrorIs(t, err, io.EOF)
}

// A response with no body keeps the server's own framing, and keep-alive being off still makes
// the server close the connection after it.
func TestServerClosesConnectionAfterHeadResponse(t *testing.T) {
	server := testserver.New(t)
	server.Handle(http.MethodHead, "/ok", func(testserver.Request) any {
		return "ok"
	})

	conn, err := net.Dial("tcp", server.Listener.Addr().String())
	require.NoError(t, err)
	t.Cleanup(func() { conn.Close() })
	require.NoError(t, conn.SetDeadline(time.Now().Add(10*time.Second)))

	_, err = io.WriteString(conn, "HEAD /ok HTTP/1.1\r\nHost: test\r\n\r\n")
	require.NoError(t, err)

	reader := bufio.NewReader(conn)
	resp, err := http.ReadResponse(reader, &http.Request{Method: http.MethodHead})
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, int64(2), resp.ContentLength)
	assert.True(t, resp.Close)

	_, err = reader.ReadByte()
	assert.ErrorIs(t, err, io.EOF)
}
