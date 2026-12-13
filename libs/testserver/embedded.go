package testserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/databricks/cli/libs/testserver/filesapi"
	"github.com/databricks/cli/libs/testserver/testsql"
)

// embeddedToken is the token every request to an embedded server is handled with, whatever
// the client sent: the standard test user's, with none of the prefixes that select a service
// principal or another mode.
const embeddedToken = "embedded"

// EmbeddedOptions configures NewEmbedded.
type EmbeddedOptions struct {
	// Host is the URL of the workspace the server stands in for. Handlers build their URLs
	// from it, and it is the host RoundTrip answers for.
	Host string

	// WorkspaceID is the ID of the workspace the server stands in for, which it reports
	// wherever the real API reports one. Empty, or not a number, reports TestWorkspaceID.
	WorkspaceID string

	// Logf receives what the handlers log, including the errors they report. Optional.
	Logf func(format string, args ...any)
}

// Embedded is the test server without a listener, serving one workspace in the process that
// creates it: RoundTrip hands a request to the handlers in memory. The test-only behavior is
// off: there are no /__testserver endpoints, no kill, fault or hook rules, no INJECT_ERROR
// trigger and no modes chosen by token, and job runs do not execute their tasks.
type Embedded struct {
	server    *Server
	workspace *FakeWorkspace
	t         *embeddedT

	workspaceHost string

	mu    sync.Mutex
	hosts map[string]*Router

	// stopped refuses new requests; inflight counts the requests being handled. mu guards
	// stopped and every inflight.Add.
	stopped  bool
	inflight sync.WaitGroup
}

// NewEmbedded builds an embedded server for the workspace at opts.Host.
func NewEmbedded(ctx context.Context, opts EmbeddedOptions) (*Embedded, error) {
	u, err := url.Parse(opts.Host)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("embedded test server: invalid host %q", opts.Host)
	}
	host := u.Scheme + "://" + u.Host

	t := &embeddedT{ctx: ctx, logf: opts.Logf}
	workspace := NewFakeWorkspace(host, embeddedToken)
	workspace.noTaskExecution = true
	// A configuration can also hold a sentinel or a UUID-style ID, which a client does not
	// compare with what the workspace reports.
	if id, err := strconv.ParseInt(opts.WorkspaceID, 10, 64); err == nil && id > 0 {
		workspace.workspaceID = id
	}
	// Only Files API 2.0, at the workspace host. A client sends presigned URLs, which the
	// default list offers, through a client of its own that does not use the fake's transport.
	workspace.filesAPI.SetEndpoints([]string{filesapi.EndpointFilesAPI2})

	e := &Embedded{
		workspace:     workspace,
		t:             t,
		workspaceHost: strings.ToLower(u.Host),
		hosts:         map[string]*Router{},
	}

	router := NewRouter()
	s := &Server{
		// Never started: it only carries the URL that parts of the server read.
		Server:         &httptest.Server{URL: host},
		Router:         router,
		t:              t,
		fakeWorkspaces: map[string]*FakeWorkspace{},
		fakeOidc:       &FakeOidc{url: host},
		hosts:          map[string]*namedHost{},
		kills:          newKillRules(),
		faults:         NewFaultRules(),
		hooks:          newHookRules(),
		sqlHandler:     testsql.New(),
		embedded:       e,
	}
	e.server = s
	e.route(router, nil)

	s.HandleFallback("GET", "/.well-known/databricks-config", func(Request) any {
		return map[string]any{
			"oidc_endpoint": host + "/oidc",
			"workspace_id":  strconv.FormatInt(workspace.WorkspaceID(), 10),
		}
	})
	addEmbeddedListHandlers(s)
	AddDefaultHandlers(s)
	return e, nil
}

// Workspace returns the workspace the server serves, for saving and loading it.
func (e *Embedded) Workspace() *FakeWorkspace {
	return e.workspace
}

// RoundTrip answers a request addressed to the workspace, or to one of the other hosts the
// handlers hand out URLs for, such as the storage behind presigned URLs. A request for any
// other host is refused without being sent.
func (e *Embedded) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Body != nil {
		defer req.Body.Close()
	}

	e.mu.Lock()
	if e.stopped {
		e.mu.Unlock()
		return nil, fmt.Errorf("the built-in fake workspace is closed: %s %s was not handled", req.Method, req.URL.Path)
	}
	e.inflight.Add(1)
	e.mu.Unlock()
	defer e.inflight.Done()

	router, ok := e.routerFor(req.URL.Host)
	if !ok {
		return nil, fmt.Errorf("the built-in fake workspace does not answer requests to %s", req.URL.Host)
	}

	// Read here so that a body the client fails to send fails the request: the handlers would
	// log the error and go on with what they got.
	var body []byte
	if req.Body != nil {
		var err error
		body, err = io.ReadAll(req.Body)
		if err != nil {
			return nil, fmt.Errorf("reading the body of %s %s: %w", req.Method, req.URL.Path, err)
		}
	}

	// The router clears RawPath; the caller's request must stay as it was.
	r := req.Clone(req.Context())
	r.Body = io.NopCloser(bytes.NewReader(body))

	rec := e.handle(router, r)
	resp := rec.Result()
	resp.Request = req
	return resp, nil
}

// handle serves r. A handler that panics fails its request, as with a listener, where the
// HTTP server recovers the panic, and does not stop the process.
func (e *Embedded) handle(router *Router, r *http.Request) (rec *httptest.ResponseRecorder) {
	rec = httptest.NewRecorder()
	defer func() {
		if p := recover(); p != nil {
			e.t.Logf("%s %s: handler panicked: %v", r.Method, r.URL.Path, p)
			rec = httptest.NewRecorder()
			writeError(rec, http.StatusInternalServerError, "INTERNAL_ERROR",
				fmt.Sprintf("the built-in fake workspace failed on %s %s: %v", r.Method, r.URL.Path, p))
		}
	}()
	if isRefusedPath(r.URL.Path) {
		writeNotModeled(rec, r)
	} else {
		router.ServeHTTP(rec, r)
	}
	return rec
}

// Close releases what the handlers hold, such as temporary directories.
func (e *Embedded) Close() {
	e.Stop()
	e.workspace.Cleanup()
	e.t.cleanup()
}

// Stop refuses new requests and waits for the ones being handled, after which the workspace no
// longer changes and can be saved. Stopping twice is fine.
func (e *Embedded) Stop() {
	e.mu.Lock()
	e.stopped = true
	e.mu.Unlock()
	e.inflight.Wait()
}

func (e *Embedded) routerFor(host string) (*Router, bool) {
	host = strings.ToLower(host)
	if host == e.workspaceHost {
		return e.server.Router, true
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	router, ok := e.hosts[host]
	return router, ok
}

// addHost is AddHost for an embedded server: the host gets a URL under a reserved name and
// RoundTrip routes to it.
func (e *Embedded) addHost(name string, router *Router, notFound HandlerFunc) string {
	host := strings.ToLower(name) + ".embedded.test"
	e.route(router, notFound)
	e.mu.Lock()
	e.hosts[host] = router
	e.mu.Unlock()
	return "https://" + host
}

// route makes router serve its requests with the workspace. A request no route matches is
// answered by notFound, or with an error naming the request.
func (e *Embedded) route(router *Router, notFound HandlerFunc) {
	router.Dispatch = func(w http.ResponseWriter, r *http.Request, handler HandlerFunc, vars map[string]string) {
		e.serve(w, r, handler, vars)
	}
	router.NotFound = func(w http.ResponseWriter, r *http.Request) {
		if notFound != nil {
			e.serve(w, r, notFound, nil)
			return
		}
		writeNotModeled(w, r)
	}
}

// serve is Server.serve without what only tests use.
func (e *Embedded) serve(w http.ResponseWriter, r *http.Request, handler HandlerFunc, vars map[string]string) {
	request := NewRequest(e.t, r, e.workspace)
	request.Vars = vars
	request.Token = embeddedToken

	respAny := handler(request)
	if respAny == nil && request.Context.Err() != nil {
		return
	}
	resp := normalizeResponse(e.t, respAny)

	maps.Copy(w.Header(), resp.Headers)
	w.WriteHeader(resp.StatusCode)
	if _, err := w.Write(resp.Body); err != nil {
		e.t.Logf("Failed to write response: %s", err)
	}
}

// presignedURLPaths mint presigned URLs. A client sends those through an HTTP client of its
// own, not the fake's transport, so an embedded server mints none, even for a client that does
// not ask /api/2.0/fs/endpoints first.
var presignedURLPaths = map[string]bool{
	"/api/2.0/fs/create-upload-part-urls": true,
	"/api/2.0/fs/create-download-url":     true,
}

// embeddedRefusedPrefixes are the paths an embedded server refuses, by prefix, with the reason.
// A route that exists for tests to steer the server belongs under /__testserver/.
var embeddedRefusedPrefixes = map[string]string{
	"/__testserver/":     "routes tests use to steer the server",
	"/testserver/":       "the storage behind presigned URLs, which an embedded server does not mint",
	"/driver-proxy-api/": "the SSH tunnel, which starts an sshd",
}

// isRefusedPath reports whether an embedded server refuses a path: those under
// embeddedRefusedPrefixes and the routes that mint presigned URLs.
func isRefusedPath(path string) bool {
	for prefix := range embeddedRefusedPrefixes {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	return presignedURLPaths[path]
}

// writeNotModeled answers a request the server has no handler for. 501 is not retried by the
// SDK, which reports the message.
func writeNotModeled(w http.ResponseWriter, r *http.Request) {
	writeError(w, http.StatusNotImplemented, "NOT_IMPLEMENTED",
		fmt.Sprintf("the built-in fake workspace does not model %s %s", r.Method, r.URL.Path))
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	body, _ := json.Marshal(map[string]string{"error_code": code, "message": message})
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

// embeddedT stands in for the testing.T the server's code reports to.
type embeddedT struct {
	ctx  context.Context
	logf func(format string, args ...any)

	mu       sync.Mutex
	cleanups []func()
}

func (t *embeddedT) Log(args ...any) { t.Logf("%s", fmt.Sprint(args...)) }

func (t *embeddedT) Logf(format string, args ...any) {
	if t.logf != nil {
		t.logf(format, args...)
	}
}

func (t *embeddedT) Error(args ...any) { t.Log(args...) }

func (t *embeddedT) Errorf(format string, args ...any) { t.Logf(format, args...) }

// Fatal and its kind stop the handler that called them; Embedded.handle recovers.
func (t *embeddedT) Fatal(args ...any) { panic(fmt.Sprint(args...)) }

func (t *embeddedT) Fatalf(format string, args ...any) { panic(fmt.Sprintf(format, args...)) }

func (t *embeddedT) Skipf(format string, args ...any) { panic(fmt.Sprintf(format, args...)) }

func (t *embeddedT) FailNow() { panic("FailNow") }

func (t *embeddedT) Helper() {}

func (t *embeddedT) Context() context.Context { return t.ctx }

func (t *embeddedT) Setenv(key, value string) {
	panic(errors.New("the embedded test server does not set environment variables"))
}

func (t *embeddedT) Cleanup(f func()) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.cleanups = append(t.cleanups, f)
}

func (t *embeddedT) TempDir() string {
	dir, err := os.MkdirTemp("", "embedded-testserver-")
	if err != nil {
		panic(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func (t *embeddedT) cleanup() {
	t.mu.Lock()
	cleanups := t.cleanups
	t.cleanups = nil
	t.mu.Unlock()
	for _, cleanup := range slices.Backward(cleanups) {
		cleanup()
	}
}
