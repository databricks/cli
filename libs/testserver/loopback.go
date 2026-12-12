package testserver

import (
	"net"
	"net/http"
	"net/http/httptest"

	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/env"
)

// LoopbackHostEnvVar sets the loopback address test servers listen on; it defaults to 127.0.0.1.
// Serverless DBR refuses IPv4 loopback connections to most ports, so its runner sets "::1".
const LoopbackHostEnvVar = "DATABRICKS_TEST_LOOPBACK_HOST"

// ListenLoopback listens on a kernel-assigned port of the loopback address.
func ListenLoopback(t testutil.TestingT) net.Listener {
	host := env.Get(t.Context(), LoopbackHostEnvVar)
	if host == "" {
		host = "127.0.0.1"
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(host, "0"))
	if err != nil {
		t.Fatalf("listen on %s: %v", host, err)
	}
	return ln
}

// NewLoopbackServer is httptest.NewServer, listening on [ListenLoopback], with keep-alives
// disabled.
//
// Every CLI process a test runs dials its own connections. With keep-alive the client closes
// them when it exits, and each one then holds an ephemeral port in TIME_WAIT for minutes on
// Windows: a full acceptance run on a Windows runner exhausts them, and dials fail with
// "bind: An operation on a socket could not be performed because the system lacked
// sufficient buffer space or because a queue was full". Without keep-alive the server
// closes each connection after its response, so the TIME_WAIT is on the server's side,
// whose port is the listening one. Handlers should also call [SetCloseDelimited], or the
// client often closes first anyway.
func NewLoopbackServer(t testutil.TestingT, handler http.Handler) *httptest.Server {
	server := &httptest.Server{
		Listener: ListenLoopback(t),
		Config:   &http.Server{Handler: handler},
	}
	server.Config.SetKeepAlivesEnabled(false)
	server.Start()
	return server
}

// SetCloseDelimited makes the response to r, with the given status and body, end at the
// server's close of the connection instead of at a Content-Length. The client then can't
// finish reading it, and close the connection, before the server closes it (see
// [NewLoopbackServer]). Call it before WriteHeader. It leaves out responses that have no body
// (HEAD, 1xx, 204, 304), and a Content-Length the handler sets wins over it.
//
// The server leaves Transfer-Encoding: identity out of the response and, with it set, doesn't
// sniff a missing Content-Type, so this sniffs it as the server would.
func SetCloseDelimited(r *http.Request, header http.Header, status int, body []byte) {
	if r.Method == http.MethodHead || status < 200 || status == http.StatusNoContent || status == http.StatusNotModified {
		return
	}
	if _, haveType := header["Content-Type"]; !haveType && header.Get("Content-Encoding") == "" && len(body) > 0 {
		header.Set("Content-Type", http.DetectContentType(body))
	}
	header.Set("Transfer-Encoding", "identity")
}
