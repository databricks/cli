package testserver

import (
	"bytes"
	"io"
	"net"
	"net/http"
	"os"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// failingConn fails its next len(errs) writes in turn, each after sending
// the number of bytes in sends, as net.TCPConn does: with the bytes sent
// before the error. Once errs is used up, a write sends everything.
type failingConn struct {
	net.Conn
	sends   []int
	errs    []error
	written bytes.Buffer
}

func (c *failingConn) Write(p []byte) (int, error) {
	if len(c.errs) == 0 {
		c.written.Write(p)
		return len(p), nil
	}
	n := min(len(p), c.sends[0])
	c.written.Write(p[:n])
	err := c.errs[0]
	c.sends, c.errs = c.sends[1:], c.errs[1:]
	return n, err
}

func writeError(errno syscall.Errno) error {
	return &net.OpError{Op: "write", Net: "tcp", Err: os.NewSyscallError("write", errno)}
}

func TestRetryNoBufferConnResumesAfterENOBUFS(t *testing.T) {
	inner := &failingConn{
		sends: []int{3, 0, 3},
		errs:  []error{writeError(syscall.ENOBUFS), writeError(syscall.ENOBUFS), writeError(syscall.ENOBUFS)},
	}
	n, err := retryNoBufferConn{inner}.Write([]byte("0123456789"))
	require.NoError(t, err)
	assert.Equal(t, 10, n)
	assert.Equal(t, "0123456789", inner.written.String())
}

func TestRetryNoBufferConnKeepsRetryingWhileSending(t *testing.T) {
	saved := noBufferMaxWait
	noBufferMaxWait = 5 * time.Millisecond
	t.Cleanup(func() { noBufferMaxWait = saved })

	// Each write sends a byte and fails; together they take over twice
	// noBufferMaxWait, with a pause of at least 1ms after each.
	sends := make([]int, 10)
	errs := make([]error, len(sends))
	for i := range sends {
		sends[i] = 1
		errs[i] = writeError(syscall.ENOBUFS)
	}
	inner := &failingConn{sends: sends, errs: errs}
	n, err := retryNoBufferConn{inner}.Write([]byte("0123456789abc"))
	require.NoError(t, err)
	assert.Equal(t, 13, n)
	assert.Equal(t, "0123456789abc", inner.written.String())
}

func TestRetryNoBufferConnGivesUpWithoutProgress(t *testing.T) {
	saved := noBufferMaxWait
	noBufferMaxWait = 20 * time.Millisecond
	t.Cleanup(func() { noBufferMaxWait = saved })

	// The first write sends 3 bytes, the rest none.
	sends := make([]int, 1000)
	sends[0] = 3
	errs := make([]error, len(sends))
	for i := range errs {
		errs[i] = writeError(syscall.ENOBUFS)
	}
	inner := &failingConn{sends: sends, errs: errs}
	n, err := retryNoBufferConn{inner}.Write([]byte("0123456789"))
	assert.ErrorIs(t, err, syscall.ENOBUFS)
	assert.Equal(t, 3, n)
	assert.Less(t, len(inner.errs), len(errs)-1, "it retried before giving up")
}

func TestRetryNoBufferConnReturnsOtherErrors(t *testing.T) {
	inner := &failingConn{sends: []int{3}, errs: []error{writeError(syscall.EPIPE)}}
	n, err := retryNoBufferConn{inner}.Write([]byte("0123456789"))
	assert.ErrorIs(t, err, syscall.EPIPE)
	assert.Equal(t, 3, n)
	assert.Equal(t, "012", inner.written.String())
}

func TestListenLoopbackAcceptsRetryingConns(t *testing.T) {
	ln := ListenLoopback(t)
	defer ln.Close()

	client, err := net.Dial("tcp", ln.Addr().String())
	require.NoError(t, err)
	defer client.Close()
	conn, err := ln.Accept()
	require.NoError(t, err)
	defer conn.Close()

	require.IsType(t, retryNoBufferConn{}, conn)
	// net/http half-closes through this interface; the wrapper must keep it.
	cw, ok := conn.(interface{ CloseWrite() error })
	require.True(t, ok)
	require.NoError(t, cw.CloseWrite())
	_, err = client.Read(make([]byte, 1))
	assert.ErrorIs(t, err, io.EOF)
}

func TestLoopbackServerHijacksTCPConn(t *testing.T) {
	hijacked := make(chan net.Conn, 1)
	server := NewLoopbackServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, _, err := w.(http.Hijacker).Hijack()
		assert.NoError(t, err)
		hijacked <- conn
	}))
	defer server.Close()

	client, err := net.Dial("tcp", server.Listener.Addr().String())
	require.NoError(t, err)
	defer client.Close()
	_, err = client.Write([]byte("GET / HTTP/1.1\r\nHost: x\r\n\r\n"))
	require.NoError(t, err)
	conn := <-hijacked
	require.NotNil(t, conn)
	defer conn.Close()
	// Tests reset a connection with SetLinger(0) on the *net.TCPConn.
	require.IsType(t, &net.TCPConn{}, conn)
}
