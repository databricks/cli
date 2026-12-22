package testserver

import (
	"bufio"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"syscall"
	"testing"
	"time"

	"github.com/databricks/cli/libs/env"
)

// LoopbackHostEnvVar sets the loopback address test servers listen on; it defaults to 127.0.0.1.
// Serverless DBR refuses IPv4 loopback connections to most ports, so its runner sets "::1".
const LoopbackHostEnvVar = "DATABRICKS_TEST_LOOPBACK_HOST"

// ListenLoopback listens on a kernel-assigned port of the loopback address.
func ListenLoopback(t testing.TB) net.Listener {
	host := env.Get(t.Context(), LoopbackHostEnvVar)
	if host == "" {
		host = "127.0.0.1"
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(host, "0"))
	if err != nil {
		t.Fatalf("listen on %s: %v", host, err)
	}
	return retryNoBufferListener{ln}
}

// NewLoopbackServer is httptest.NewServer, listening on [ListenLoopback].
func NewLoopbackServer(t testing.TB, handler http.Handler) *httptest.Server {
	server := &httptest.Server{
		Listener: ListenLoopback(t),
		Config:   &http.Server{Handler: rawHijackHandler(handler)},
	}
	server.Start()
	return server
}

// retryNoBufferListener retries the writes of the connections it accepts that
// fail with ENOBUFS. Under load, macOS fails a loopback write with "no buffer
// space available" where Linux would block until the client reads. net/http
// then drops the connection mid-body, and the client sends the rest again, so
// a test that records requests sees one it didn't expect.
type retryNoBufferListener struct {
	net.Listener
}

func (l retryNoBufferListener) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return retryNoBufferConn{conn}, nil
}

// noBufferMaxWait bounds how long a write retries without sending a byte, so
// that a client that stops reading still fails the write. A variable for
// tests.
var noBufferMaxWait = 5 * time.Second

type retryNoBufferConn struct {
	net.Conn
}

func (c retryNoBufferConn) Write(p []byte) (int, error) {
	written := 0
	delay := time.Millisecond
	deadline := time.Now().Add(noBufferMaxWait)
	for {
		// A failed write returns the bytes it sent before the error.
		n, err := c.Conn.Write(p[written:])
		written += n
		if err == nil || !errors.Is(err, syscall.ENOBUFS) {
			return written, err
		}
		if n > 0 {
			// A large body can make progress for longer than noBufferMaxWait.
			delay = time.Millisecond
			deadline = time.Now().Add(noBufferMaxWait)
		} else if time.Now().After(deadline) {
			return written, err
		}
		time.Sleep(delay)
		delay = min(2*delay, 50*time.Millisecond)
	}
}

// CloseWrite keeps the half-close that net/http uses before it closes a
// connection whose request body it didn't read.
func (c retryNoBufferConn) CloseWrite() error {
	return c.Conn.(*net.TCPConn).CloseWrite()
}

// rawHijackHandler hands handlers that hijack the connection the
// *net.TCPConn under [retryNoBufferConn], so that they can still set its
// linger to reset it. Their writes skip the retry; they write a few bytes at
// most.
func rawHijackHandler(handler http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handler.ServeHTTP(rawHijackWriter{w}, r)
	})
}

type rawHijackWriter struct {
	http.ResponseWriter
}

func (w rawHijackWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, rw, err := http.NewResponseController(w.ResponseWriter).Hijack()
	if err != nil {
		return nil, nil, err
	}
	return conn.(retryNoBufferConn).Conn, rw, nil
}

func (w rawHijackWriter) Flush() {
	_ = http.NewResponseController(w.ResponseWriter).Flush()
}

// Unwrap lets http.ResponseController reach the other methods of w.
func (w rawHijackWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}
