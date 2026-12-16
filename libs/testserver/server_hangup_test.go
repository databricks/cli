package testserver_test

import (
	"bufio"
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"

	"github.com/databricks/cli/libs/testserver"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// errorRecorder is a testing.T whose Errorf is recorded instead of failing the
// test, so that a test can check what the server reported.
type errorRecorder struct {
	*testing.T
	mu     sync.Mutex
	errors []string
}

func (r *errorRecorder) Errorf(format string, args ...any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.errors = append(r.errors, fmt.Sprintf(format, args...))
}

// A client that closes the connection partway through a response body isn't a
// server error, whether or not the OS lets the server's write fail.
func TestServerIgnoresClientHangUpDuringResponse(t *testing.T) {
	rec := &errorRecorder{T: t}
	server := testserver.New(rec)
	// Far more than the socket buffers hold, so that the write fails on every OS.
	body := []byte(strings.Repeat("x", 64<<20))
	server.Handle("GET", "/big", func(testserver.Request) any { return testserver.Response{Body: body} })

	conn, err := net.Dial("tcp", strings.TrimPrefix(server.URL, "http://"))
	require.NoError(t, err)
	_, err = fmt.Fprintf(conn, "GET /big HTTP/1.1\r\nHost: x\r\n\r\n")
	require.NoError(t, err)
	// Read only the status line, then hang up.
	status, err := bufio.NewReader(conn).ReadString('\n')
	require.NoError(t, err)
	require.Equal(t, "HTTP/1.1 200 OK\r\n", status)
	require.NoError(t, conn.(*net.TCPConn).SetLinger(0))
	require.NoError(t, conn.Close())

	// Close waits for the handler to finish writing.
	server.Close()
	rec.mu.Lock()
	defer rec.mu.Unlock()
	assert.Empty(t, rec.errors)
}
