package testserver

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/databricks/cli/libs/testserver/filesapi"
	"github.com/databricks/cli/libs/testserver/testsql"
)

const testPidKey = "test-pid"

var testPidRegex = regexp.MustCompile(testPidKey + `/(\d+)`)

// IsLocalhostProbe reports whether r is an external port-classification probe
// rather than traffic from the CLI-under-test or its helper scripts.
//
// Some Databricks-internal development environments run a port watcher that
// auto-forwards every new localhost listener and probes it to decide whether it
// speaks HTTP or HTTPS, connecting back and sending `HEAD / HTTP/1.0` with
// `Host: localhost`. All legitimate test traffic is configured against
// 127.0.0.1:PORT (or [::1]:PORT, see [LoopbackHostEnvVar]), so the Host is the
// reliable discriminator: a request whose host is bare "localhost" never
// originates from the test. The method and path
// checks keep the match tight so a genuinely misdirected request still surfaces.
func IsLocalhostProbe(r *http.Request) bool {
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return host == "localhost" && r.Method == http.MethodHead && r.URL.Path == "/"
}

func ExtractPidFromHeaders(headers http.Header) int {
	ua := headers.Get("User-Agent")
	matches := testPidRegex.FindStringSubmatch(ua)
	if len(matches) < 2 {
		return 0
	}
	pid, err := strconv.Atoi(matches[1])
	if err != nil {
		return 0
	}
	return pid
}

type Server struct {
	*httptest.Server
	*Router

	t           testing.TB
	inMemory    bool
	CompactJSON bool

	fakeWorkspaces map[string]*FakeWorkspace
	fakeOidc       *FakeOidc
	mu             sync.RWMutex

	// presignKeys name a token's workspace in the fake's part and download
	// URLs (see filesapi).
	presignKeys filesapi.PresignKeys

	// hosts are the fake's other hosts, by name (see AddHost). mu guards it.
	hosts map[string]*namedHost

	kills  *killRules
	faults *FaultRules
	hooks  *hookRules
	// requestFaults maps a test's token scope (see RequestFaults) to its request faults.
	requestFaults map[string]*RequestFaults

	// recordWorkspaces makes new workspaces recorded (see RecordWorkspaces). mu guards it.
	recordWorkspaces bool

	sqlHandler *testsql.Handler
	// Genie submits SQL while holding a workspace lock. Using mu here would
	// reverse the lock order in activationWorkspace.
	sqlStatementWarehousesMu sync.Mutex
	// sqlStatementWarehouses names the warehouse that ran each statement, by statement ID.
	sqlStatementWarehouses map[string]string

	RequestCallback  func(request *Request)
	ResponseCallback func(request *Request, response *EncodedResponse)

	// JobTaskRuntime serves the job tasks the server runs the run's credential at
	// /Workspace/.proc/self, as Databricks compute does (see
	// FakeWorkspace.prepareTaskProcess). Linux only; set it before the first request.
	JobTaskRuntime bool
}

type Request struct {
	Method    string
	URL       *url.URL
	Headers   http.Header
	Body      []byte
	Vars      map[string]string
	Workspace *FakeWorkspace
	Context   context.Context
	Token     string `json:"-"`

	// InjectedFault is the kind of fault this request gets, from the fault set with
	// RequestFaults.Set or from the RequestInterceptor set instead, or "".
	InjectedFault string

	// bodyErr is why the body couldn't be read in full, such as a client killed mid-upload.
	bodyErr error
}

type Response struct {
	StatusCode int
	Headers    http.Header
	Body       any
}

type EncodedResponse struct {
	StatusCode int
	Headers    http.Header
	Body       []byte
}

func NewRequest(t testing.TB, r *http.Request, fakeWorkspace *FakeWorkspace) Request {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		t.Logf("Error while reading request body: %s", err)
	}

	return Request{
		Method:    r.Method,
		URL:       r.URL,
		Headers:   r.Header,
		Body:      body,
		Workspace: fakeWorkspace,
		Context:   r.Context(),
		Token:     getToken(r),
		bodyErr:   err,
	}
}

func normalizeResponse(t testing.TB, resp any, compact bool) EncodedResponse {
	result := normalizeResponseBody(t, resp, compact)
	if result.StatusCode == 0 {
		result.StatusCode = 200
	}
	return result
}

func marshalResponseJSON(v any, compact bool) ([]byte, error) {
	if compact {
		return json.Marshal(v)
	}
	return json.MarshalIndent(v, "", "    ")
}

func normalizeResponseBody(t testing.TB, resp any, compact bool) EncodedResponse {
	if isNil(resp) {
		t.Errorf("Handler must not return nil")
		return EncodedResponse{StatusCode: 500}
	}

	respBytes, ok := resp.([]byte)
	if ok {
		return EncodedResponse{
			Body:    respBytes,
			Headers: getHeaders(respBytes),
		}
	}

	respString, ok := resp.(string)
	if ok {
		return EncodedResponse{
			Body:    []byte(respString),
			Headers: getHeaders([]byte(respString)),
		}
	}

	respStruct, ok := resp.(Response)
	if ok {
		if isNil(respStruct.Body) {
			return EncodedResponse{
				StatusCode: respStruct.StatusCode,
				Headers:    respStruct.Headers,
				Body:       []byte{},
			}
		}

		bytesVal, isBytes := respStruct.Body.([]byte)
		if isBytes {
			return EncodedResponse{
				StatusCode: respStruct.StatusCode,
				Headers:    respStruct.Headers,
				Body:       bytesVal,
			}
		}

		stringVal, isString := respStruct.Body.(string)
		if isString {
			return EncodedResponse{
				StatusCode: respStruct.StatusCode,
				Headers:    respStruct.Headers,
				Body:       []byte(stringVal),
			}
		}

		respBytes, err := marshalResponseJSON(respStruct.Body, compact)
		if err != nil {
			t.Errorf("JSON encoding error: %s", err)
			return EncodedResponse{
				StatusCode: 500,
				Body:       []byte("internal error"),
			}
		}

		headers := respStruct.Headers
		if headers == nil {
			headers = getJsonHeaders()
		}

		return EncodedResponse{
			StatusCode: respStruct.StatusCode,
			Headers:    headers,
			Body:       respBytes,
		}
	}

	respBytes, err := marshalResponseJSON(resp, compact)
	if err != nil {
		t.Errorf("JSON encoding error: %s", err)
		return EncodedResponse{
			StatusCode: 500,
			Body:       []byte("internal error"),
		}
	}

	return EncodedResponse{
		Body:    respBytes,
		Headers: getJsonHeaders(),
	}
}

func getJsonHeaders() http.Header {
	return map[string][]string{
		"Content-Type": {"application/json"},
	}
}

func getHeaders(value []byte) http.Header {
	if json.Valid(value) {
		return getJsonHeaders()
	} else {
		return map[string][]string{
			"Content-Type": {"text/plain"},
		}
	}
}

// New starts a testserver listening on a loopback TCP port.
func New(t testing.TB) *Server {
	return newServer(t, false)
}

// NewInMemory creates a testserver that serves requests in memory without
// opening any sockets. Call [Server.RoundTripper] to route HTTP clients to it.
func NewInMemory(t testing.TB) *Server {
	return newServer(t, true)
}

func newServer(t testing.TB, inMemory bool) *Server {
	router := NewRouter()
	kills := newKillRules()
	faults := NewFaultRules()

	var server *httptest.Server
	if inMemory {
		server = &httptest.Server{URL: "http://testserver.test"}
	} else {
		server = NewLoopbackServer(t, withKillRules(t, kills, router, getToken))
		t.Cleanup(server.Close)
	}

	s := &Server{
		Server:         server,
		Router:         router,
		t:              t,
		inMemory:       inMemory,
		CompactJSON:    inMemory,
		fakeWorkspaces: map[string]*FakeWorkspace{},
		fakeOidc:       &FakeOidc{url: server.URL},
		hosts:          map[string]*namedHost{},
		kills:          kills,
		faults:         faults,
		hooks:          newHookRules(),
		sqlHandler:     testsql.New(),

		sqlStatementWarehouses: map[string]string{},
	}
	router.Dispatch = func(w http.ResponseWriter, r *http.Request, handler HandlerFunc, vars map[string]string) {
		s.serve(WorkspaceHost, w, r, handler, vars)
	}

	t.Cleanup(func() {
		for _, ws := range s.fakeWorkspaces {
			ws.Cleanup()
		}
	})

	// Set up the not found handler as fallback
	notFoundFunc := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Answer external port-classification probes benignly instead of failing
		// the test with a spurious "No handler" error. See IsLocalhostProbe.
		if IsLocalhostProbe(r) {
			w.WriteHeader(http.StatusOK)
			return
		}

		pattern := r.Method + " " + r.URL.Path
		bodyBytes, err := io.ReadAll(r.Body)
		var body string
		if err != nil {
			body = fmt.Sprintf("failed to read the body: %s", err)
		} else {
			body = fmt.Sprintf("[%d bytes] %s", len(bodyBytes), bodyBytes)
		}

		t.Errorf(`No handler for URL: %s
Body: %s

For acceptance tests, add this to test.toml:
[[Server]]
Pattern = %q
Response.Body = '<response body here>'
# Response.StatusCode = <response code if not 200>
`, r.URL, body, pattern)

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotImplemented)

		resp := map[string]string{
			"message": "No stub found for pattern: " + pattern,
		}

		respBytes, err := json.Marshal(resp)
		if err != nil {
			t.Errorf("JSON encoding error: %s", err)
			respBytes = []byte("{\"message\": \"JSON encoding error\"}")
		}

		if _, err := w.Write(respBytes); err != nil {
			t.Errorf("Response write error: %s", err)
		}
	})
	router.NotFound = notFoundFunc

	// Register test-only endpoints for setting up kill, fault and hook rules from scripts.
	if inMemory {
		// Kills and truncated bodies act on the connection, which an in-memory server has none
		// of: a kill would stop the test process and a cut body would arrive whole. Refuse them
		// instead of returning an answer the loopback server wouldn't.
		s.Handle("POST", "/__testserver/kill", func(Request) any {
			return Response{StatusCode: 501, Body: map[string]string{"error": "kill rules need a loopback testserver (testserver.New)"}}
		})
		fault := faultEndpointHandler(s.faults, s.knownHost)
		s.Handle("POST", "/__testserver/fault", func(req Request) any {
			var rule struct {
				Truncate bool `json:"truncate"`
			}
			if json.Unmarshal(req.Body, &rule) == nil && rule.Truncate {
				return Response{StatusCode: 501, Body: map[string]string{"error": "truncate faults need a loopback testserver (testserver.New)"}}
			}
			return fault(req)
		})
	} else {
		s.Handle("POST", "/__testserver/kill", killEndpointHandler(s.kills))
		s.Handle("POST", "/__testserver/fault", faultEndpointHandler(s.faults, s.knownHost))
	}
	s.Handle("POST", "/__testserver/hook", hookEndpointHandler(s.hooks))
	s.Handle("POST", "/__testserver/genie/agents/{genie_agent_id}/move", func(req Request) any {
		return req.Workspace.GenieAgentMove(req)
	})
	s.Handle(
		"POST", "/__testserver/pipelines/{pipeline_id}/updates/{update_id}/graph",
		func(req Request) any { return req.Workspace.PipelineGraphRecord(req) },
	)
	s.Handle("POST", "/__testserver/git-webhooks/webhook-triggers/{trigger_id}/attempts", func(req Request) any {
		return req.Workspace.GitWebhooksPush(req)
	})

	// Register a default handler for the SDK's host metadata discovery endpoint.
	// The SDK resolves this during config initialization (as of v0.126.0) to
	// determine workspace/account IDs, cloud, and OIDC endpoints. Without this
	// handler, any test that creates an SDK client against this server would fail
	// with "No handler for URL: /.well-known/databricks-config". It is a
	// fallback so that test stubs can serve other host metadata.
	s.HandleFallback("GET", "/.well-known/databricks-config", func(_ Request) any {
		return map[string]any{
			"oidc_endpoint": server.URL + "/oidc",
			"workspace_id":  strconv.Itoa(TestWorkspaceID),
		}
	})

	return s
}

// workspaceKeyForToken strips the identity prefix so a test's user, primary SP,
// and guest tokens resolve to the same FakeWorkspace and share state. The uuid
// suffix keeps distinct tests isolated.
func workspaceKeyForToken(token string) string {
	for _, prefix := range []string{UserNameTokenPrefix, ServicePrincipalTokenPrefix, GuestServicePrincipalTokenPrefix} {
		if s, ok := strings.CutPrefix(token, prefix); ok {
			return s
		}
	}
	return token
}

// WorkspaceSnapshot returns the exported state of the fake workspace of token as JSON, so a test
// can compare what two runs left on the server. Unexported state, such as workspace files, is not
// in it.
func (s *Server) WorkspaceSnapshot(token string) ([]byte, error) {
	ws := s.getWorkspaceForToken(token)
	if ws == nil {
		return nil, errors.New("workspace snapshot: no token")
	}
	ws.mu.Lock()
	defer ws.mu.Unlock()
	return json.Marshal(ws)
}

func (s *Server) getWorkspaceForToken(token string) *FakeWorkspace {
	if token == "" {
		return nil
	}

	key := workspaceKeyForToken(token)

	s.mu.RLock()
	ws, ok := s.fakeWorkspaces[key]
	s.mu.RUnlock()
	if ok {
		return ws
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if ws, ok := s.fakeWorkspaces[key]; ok {
		return ws
	}
	if s.recordWorkspaces {
		ws = newRecordedWorkspace(s.URL, token, time.Now().UnixNano())
	} else {
		ws = NewFakeWorkspace(s.URL, token)
	}
	ws.jobTaskRuntime = s.JobTaskRuntime
	s.fakeWorkspaces[key] = ws
	return ws
}

// WorkspaceHost names the workspace host, the one at the server's URL, in fault
// rules (see AddHost).
const WorkspaceHost = "workspace"

// withKillRules wraps router so kill rules fire for ALL requests, including
// those with no registered handler that would otherwise bypass serve() entirely.
// tokenOf names the request's token, as kill rules are the token's.
func withKillRules(t testing.TB, kills *killRules, router *Router, tokenOf func(*http.Request) string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := tokenOf(r)
		if kills.check(t, r.Method, r.URL.Path, token, r.Header) {
			return
		}
		router.ServeHTTP(w, r)
	})
}

// requestToken is the token of a request to any of the server's hosts: its
// bearer token or, for a presigned URL, which carries none, the token its path
// names. serve and the named hosts' kill rules find the workspace by it.
func (s *Server) requestToken(r *http.Request) string {
	if token := getToken(r); token != "" {
		return token
	}
	return s.presignKeys.Token(r.URL.Path)
}

// knownHost reports whether name is the workspace host or one AddHost added.
func (s *Server) knownHost(name string) bool {
	if name == WorkspaceHost {
		return true
	}
	s.mu.RLock()
	_, ok := s.hosts[name]
	s.mu.RUnlock()
	return ok
}

// namedHost is one of the fake's other hosts (see AddHost).
type namedHost struct {
	url    string
	router *Router
}

// AddHost starts another host of the fake, such as the cloud storage behind
// presigned URLs, on a listener of its own, and returns its URL. Its routes,
// added with HandleOn, are served like the workspace's: by serve, with the
// same fake workspaces, fault rules (which can name the host), kill rules,
// hooks, callbacks and request log. A request no route matches is answered by
// notFound, which is required: each host answers one as its own API does.
// Adding a host that exists returns its URL.
func (s *Server) AddHost(name string, notFound HandlerFunc) string {
	if notFound == nil {
		s.t.Fatalf("AddHost(%q): notFound is required", name)
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if host, ok := s.hosts[name]; ok {
		return host.url
	}
	router := NewRouter()
	router.Dispatch = func(w http.ResponseWriter, r *http.Request, handler HandlerFunc, vars map[string]string) {
		s.serve(name, w, r, handler, vars)
	}
	router.NotFound = func(w http.ResponseWriter, r *http.Request) {
		// As on the workspace host: answer a port-classification probe without
		// recording it as a test request. See IsLocalhostProbe.
		if IsLocalhostProbe(r) {
			w.WriteHeader(http.StatusOK)
			return
		}
		s.serve(name, w, r, notFound, nil)
	}
	var url string
	if s.inMemory {
		url = "http://" + name + ".testserver.test"
	} else {
		server := NewLoopbackServer(s.t, withKillRules(s.t, s.kills, router, s.requestToken))
		s.t.Cleanup(server.Close)
		url = server.URL
	}
	s.hosts[name] = &namedHost{url: url, router: router}
	return url
}

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

type inMemResponseWriter struct {
	header      http.Header
	buf         bytes.Buffer
	statusCode  int
	wroteHeader bool
	// conn is set once a handler hijacks the connection, as the reset and truncated request
	// faults do; what they write to it is the whole response.
	conn *inMemConn
}

// Hijack hands the handler a connection that records what it writes, so the request faults that
// cut or reset the connection work without a socket.
func (w *inMemResponseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	w.conn = &inMemConn{}
	return w.conn, bufio.NewReadWriter(bufio.NewReader(w.conn), bufio.NewWriter(w.conn)), nil
}

func (w *inMemResponseWriter) Header() http.Header {
	if w.header == nil {
		w.header = make(http.Header, 2)
	}
	return w.header
}

func (w *inMemResponseWriter) WriteHeader(code int) {
	if w.wroteHeader {
		return
	}
	w.statusCode = code
	w.wroteHeader = true
}

func (w *inMemResponseWriter) Write(p []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	return w.buf.Write(p)
}

// result returns the response the handler wrote, or for a hijacked connection what a client
// reads from the bytes written to it: a reset connection if there are none, and otherwise the
// response they hold, whose body fails with io.ErrUnexpectedEOF if it was cut short.
func (w *inMemResponseWriter) result(req *http.Request) (*http.Response, error) {
	if w.conn != nil {
		if w.conn.buf.Len() == 0 {
			// The message the SDK retries on (see isRetriableUrlError in its httpclient).
			return nil, &net.OpError{Op: "read", Net: "tcp", Err: os.NewSyscallError("read", syscall.ECONNRESET)}
		}
		return http.ReadResponse(bufio.NewReader(bytes.NewReader(w.conn.buf.Bytes())), req)
	}
	code := w.statusCode
	if code == 0 {
		code = http.StatusOK
	}
	var body io.ReadCloser = http.NoBody
	n := int64(w.buf.Len())
	if n > 0 {
		body = io.NopCloser(bytes.NewReader(w.buf.Bytes()))
	}
	header := w.header
	if header == nil {
		header = make(http.Header)
	}
	return &http.Response{
		Status:        strconv.Itoa(code) + " " + http.StatusText(code),
		StatusCode:    code,
		Proto:         "HTTP/1.1",
		ProtoMajor:    1,
		ProtoMinor:    1,
		Header:        header,
		Body:          body,
		ContentLength: n,
		Request:       req,
	}, nil
}

// inMemConn is the connection inMemResponseWriter.Hijack returns. It records what is written
// and has nothing to read.
type inMemConn struct {
	buf bytes.Buffer
}

func (c *inMemConn) Read([]byte) (int, error)         { return 0, io.EOF }
func (c *inMemConn) Write(p []byte) (int, error)      { return c.buf.Write(p) }
func (c *inMemConn) Close() error                     { return nil }
func (c *inMemConn) LocalAddr() net.Addr              { return &net.TCPAddr{} }
func (c *inMemConn) RemoteAddr() net.Addr             { return &net.TCPAddr{} }
func (c *inMemConn) SetDeadline(time.Time) error      { return nil }
func (c *inMemConn) SetReadDeadline(time.Time) error  { return nil }
func (c *inMemConn) SetWriteDeadline(time.Time) error { return nil }

// RoundTripper returns an http.RoundTripper that dispatches requests directly to
// this server's workspace and named-host routers in memory, without network sockets.
func (s *Server) RoundTripper() http.RoundTripper {
	workspaceHandler := withKillRules(s.t, s.kills, s.Router, getToken)
	workspaceHost := hostFromURL(s.URL)
	return roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		if req.Body != nil && req.Body != http.NoBody {
			defer req.Body.Close()
		}
		var handler http.Handler
		if req.URL.Host == workspaceHost {
			handler = workspaceHandler
		} else {
			s.mu.RLock()
			for _, h := range s.hosts {
				if hostFromURL(h.url) == req.URL.Host {
					handler = withKillRules(s.t, s.kills, h.router, s.requestToken)
					break
				}
			}
			s.mu.RUnlock()
		}
		if handler == nil {
			return nil, fmt.Errorf("in-memory testserver: unexpected external request to %s", req.URL)
		}
		u := *req.URL
		r := *req
		r.URL = &u
		if r.Body == nil {
			r.Body = http.NoBody
		}
		r.Host = u.Host
		r.RequestURI = u.RequestURI()
		var rec inMemResponseWriter
		handler.ServeHTTP(&rec, &r)
		// Over a socket the client sees a canceled request fail, not the handler's partial answer.
		if err := req.Context().Err(); err != nil {
			return nil, err
		}
		return rec.result(req)
	})
}

func hostFromURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	return u.Host
}

// HostURLs returns the URLs of the hosts AddHost added, by name.
func (s *Server) HostURLs() map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	urls := make(map[string]string, len(s.hosts))
	for name, host := range s.hosts {
		urls[name] = host.url
	}
	return urls
}

// HandleOn registers handler for method and path on the named host, which
// AddHost added. First registration wins, as with Handle.
func (s *Server) HandleOn(host, method, path string, handler HandlerFunc) {
	s.mu.Lock()
	h, ok := s.hosts[host]
	s.mu.Unlock()
	if !ok {
		s.t.Fatalf("HandleOn: unknown host %q", host)
		return
	}
	h.router.Handle(method, path, handler)
}

func (s *Server) serve(host string, w http.ResponseWriter, r *http.Request, handler HandlerFunc, vars map[string]string) {
	token := s.requestToken(r)

	// Each test uses unique DATABRICKS_TOKEN, we simulate each token having
	// it's own fake fakeWorkspace to avoid interference between tests.
	fakeWorkspace := s.getWorkspaceForToken(token)

	request := NewRequest(s.t, r, fakeWorkspace)
	if request.bodyErr != nil {
		// A backend never sees a request whose body was cut off, so it can't store the part that
		// arrived, as a file import handler would.
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	request.Vars = vars
	// A presigned URL carries no bearer token; its path names the token instead.
	request.Token = token
	requestFaults := s.requestFaultsFor(token)
	var recorded int
	request.InjectedFault, recorded = requestFaults.Next(r.Method, r.URL, r.Header, request.Body)

	if s.RequestCallback != nil {
		s.RequestCallback(&request)
	}

	if request.InjectedFault != "" && !FaultRunsHandler(request.InjectedFault) {
		s.writeRequestFault(w, &request, request.InjectedFault, EncodedResponse{})
		return
	}

	var resp EncodedResponse

	fault := s.faults.CheckHost(host, r.Method, r.URL.Path, token, request.Body)

	if fault == nil || fault.AfterHandler {
		if bytes.Contains(request.Body, []byte("INJECT_ERROR")) {
			resp = EncodedResponse{
				StatusCode: 500,
				Body:       []byte("INJECTED"),
			}
		} else {
			var answered bool
			resp, answered = s.runHandler(host, handler, request)
			if !answered {
				return
			}
		}
		requestFaults.Responded(recorded, resp)
	}

	if fault != nil && !fault.Truncate {
		resp = EncodedResponse{
			StatusCode: fault.StatusCode,
			Body:       []byte(fault.Body),
			Headers:    getJsonHeaders(),
		}
	}

	// The request is handled, or failed by a fault, and not answered yet: what a hook sends now
	// lands between this request and the client's next one.
	if hook := s.hooks.check(r.Method, r.URL.Path, token); hook != nil {
		s.sendHookRequest(r.Context(), token, hook)
	}

	if request.InjectedFault != "" {
		s.writeRequestFault(w, &request, request.InjectedFault, resp)
		return
	}

	if fault != nil && fault.Truncate {
		s.writeTruncatedResponse(w, &request, resp)
		return
	}

	s.writeResponse(w, &request, resp)
}

// runHandler runs handler and encodes its response. answered is false when the client canceled the
// request and the handler gave up on it.
func (s *Server) runHandler(host string, handler HandlerFunc, request Request) (resp EncodedResponse, answered bool) {
	recorded := request.Workspace.record(host, &request)
	// Deferred so that a handler that panics doesn't keep the recorder, and the workspace, locked.
	defer func() { recorded(resp) }()
	respAny := handler(request)
	if respAny == nil && request.Context.Err() != nil {
		return EncodedResponse{}, false
	}
	return normalizeResponse(s.t, respAny, s.CompactJSON && s.ResponseCallback == nil), true
}

func (s *Server) writeResponse(w http.ResponseWriter, request *Request, resp EncodedResponse) {
	maps.Copy(w.Header(), resp.Headers)

	w.WriteHeader(resp.StatusCode)

	s.notifyResponse(request, resp)

	s.writeBody(w, request, resp.Body)
}

// writeTruncatedResponse writes resp with its body cut halfway, for a fault rule with truncate set.
func (s *Server) writeTruncatedResponse(w http.ResponseWriter, request *Request, resp EncodedResponse) {
	// The client reads no body for HEAD, 204 or 304, so cutting it would go unnoticed and use up
	// the rule.
	if request.Method == http.MethodHead || resp.StatusCode == http.StatusNoContent || resp.StatusCode == http.StatusNotModified {
		s.t.Errorf("truncate fault on %s %s: the response has no body to cut", request.Method, request.URL.Path)
	}
	maps.Copy(w.Header(), resp.Headers)
	// Promise the whole body and send half of it: net/http closes a connection whose handler wrote
	// less than its Content-Length, so the client reads "unexpected EOF". The Content-Length is the
	// real one, as when a real connection breaks mid-body, so that a client can resume the rest with
	// a Range request; an empty body promises one byte, so that it is cut off too.
	w.Header().Set("Content-Length", strconv.Itoa(max(len(resp.Body), 1)))

	w.WriteHeader(resp.StatusCode)

	s.notifyResponse(request, resp)

	s.writeBody(w, request, resp.Body[:len(resp.Body)/2])
}

func (s *Server) writeBody(w http.ResponseWriter, request *Request, body []byte) {
	if _, err := w.Write(body); err != nil {
		if clientHungUp(request.Context, err) {
			s.t.Logf("Client closed the connection during the response: %s", err)
			return
		}
		s.t.Errorf("Failed to write response: %s", err)
		return
	}
}

// clientHungUp reports whether a failed write of a response body is the
// client closing the connection before reading all of it, which a test of a
// broken download does on purpose. Whether the write sees it depends on the
// OS's socket buffers: Linux usually takes the whole body, macOS fails the
// write with EPIPE.
func clientHungUp(ctx context.Context, err error) bool {
	return ctx.Err() != nil || errors.Is(err, syscall.EPIPE) || errors.Is(err, syscall.ECONNRESET)
}

func (s *Server) notifyResponse(request *Request, resp EncodedResponse) {
	if s.ResponseCallback != nil {
		s.ResponseCallback(request, &resp)
	}
}

func getToken(r *http.Request) string {
	header := r.Header.Get("Authorization")
	prefix := "Bearer "

	if !strings.HasPrefix(header, prefix) {
		return ""
	}

	return header[len(prefix):]
}

func isNil(i any) bool {
	if i == nil {
		return true
	}
	v := reflect.ValueOf(i)
	switch v.Kind() {
	case reflect.Chan, reflect.Func, reflect.Map, reflect.Pointer, reflect.Interface, reflect.Slice:
		return v.IsNil()
	default:
		return false
	}
}
