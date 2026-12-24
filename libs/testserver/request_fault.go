package testserver

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// Request fault kinds, each a backend failure we have seen from a real workspace. Status kinds
// answer instead of the handler, so the request has no effect. Kinds ending in "-after" run the
// handler first and lose its response, as when a gateway times out or a connection drops after
// the backend applied the request. Every 5xx comes in both forms: the CLI can't tell them apart,
// so it has to recover a create that may have been applied.
const (
	FaultTooManyRequests    = "429"
	FaultInternalError      = "500"
	FaultInternalErrorLate  = "500-after"
	FaultBadGateway         = "502"
	FaultBadGatewayLate     = "502-after"
	FaultUnavailable        = "503"
	FaultUnavailableLate    = "503-after"
	FaultGatewayTimeout     = "504"
	FaultGatewayTimeoutLate = "504-after"
	FaultReset              = "reset"
	FaultResetLate          = "reset-after"
	FaultTruncatedLate      = "eof-after"
)

// RequestFaultKinds lists every kind RequestFaults.Set accepts.
var RequestFaultKinds = []string{
	FaultTooManyRequests,
	FaultInternalError,
	FaultInternalErrorLate,
	FaultBadGateway,
	FaultBadGatewayLate,
	FaultUnavailable,
	FaultUnavailableLate,
	FaultGatewayTimeout,
	FaultGatewayTimeoutLate,
	FaultReset,
	FaultResetLate,
	FaultTruncatedLate,
}

// faultStatusResponses are the responses of the status kinds. The bodies match what the workspace
// API (JSON) and its Envoy gateway (plain text) send.
var faultStatusResponses = map[string]EncodedResponse{
	FaultTooManyRequests: jsonFaultResponse(http.StatusTooManyRequests, "REQUEST_LIMIT_EXCEEDED", "Injected fault: too many requests."),
	FaultInternalError:   jsonFaultResponse(http.StatusInternalServerError, "INTERNAL_ERROR", "Injected fault: internal error."),
	FaultBadGateway:      textFaultResponse(http.StatusBadGateway, "upstream connect error or disconnect/reset before headers. reset reason: connection termination"),
	FaultUnavailable:     jsonFaultResponse(http.StatusServiceUnavailable, "TEMPORARILY_UNAVAILABLE", "Injected fault: service unavailable."),
	FaultGatewayTimeout:  textFaultResponse(http.StatusGatewayTimeout, "upstream request timeout"),
}

func jsonFaultResponse(status int, errorCode, message string) EncodedResponse {
	return EncodedResponse{
		StatusCode: status,
		Headers:    getJsonHeaders(),
		Body:       fmt.Appendf(nil, `{"error_code": %q, "message": %q}`, errorCode, message),
	}
}

func textFaultResponse(status int, body string) EncodedResponse {
	return EncodedResponse{
		StatusCode: status,
		Headers:    http.Header{"Content-Type": {"text/plain"}},
		Body:       []byte(body),
	}
}

// NoFaultHeader marks a request that a test helper sends, such as replay_tfstate.py setting up
// remote state, rather than the CLI under test. Such requests are not counted or failed: the
// point is to check that the CLI retries, and the helpers do not.
const NoFaultHeader = "X-Databricks-Test-No-Fault"

// RequestFault selects the request to fail and how. Request is a request key (see
// RequestFaults.SetKey) or a pattern of them, where "*" matches within a path segment and "**"
// across segments. Occurrence picks the n-th request matching it (1-based), so a test that
// lists the same path several times can fail any one of them.
type RequestFault struct {
	Request    string `json:"request"`
	Occurrence int    `json:"occurrence"`
	Kind       string `json:"kind"`
}

// FiredRequestFault describes the request a fault was injected into.
type FiredRequestFault struct {
	RequestFault
	// Key is the key of the failed request, which Request may be a pattern of.
	Key    string `json:"key"`
	Method string `json:"method"`
	Path   string `json:"path"`
}

// RequestFaults tracks the requests of one test and fails the one planned, if any. Get it with
// Server.RequestFaults.
type RequestFaults struct {
	mu      sync.Mutex
	key     func(method, path string, query url.Values) string
	keys    []string
	planned *RequestFault
	pattern *regexp.Regexp
	matched int
	fired   *FiredRequestFault
	// selfFaulted is set once the test calls one of selfFaultEndpoints, to kill, fail or interleave
	// requests itself.
	selfFaulted bool
}

// RequestFaults returns the request faults of the test that authenticates with token, creating
// them on first use. A server shared by tests tells them apart by their tokens, as it does for
// their fake workspaces; requests without a token belong to no test there and are never failed.
// A server of a single test passes "" to cover all its requests, with a token or without.
func (s *Server) RequestFaults(token string) *RequestFaults {
	s.mu.Lock()
	defer s.mu.Unlock()
	scope := requestFaultScope(token)
	if s.requestFaults == nil {
		s.requestFaults = map[string]*RequestFaults{}
	}
	if s.requestFaults[scope] == nil {
		s.requestFaults[scope] = &RequestFaults{}
	}
	return s.requestFaults[scope]
}

// RemoveRequestFaults drops the request faults RequestFaults returned for token.
func (s *Server) RemoveRequestFaults(token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.requestFaults, requestFaultScope(token))
}

// requestFaultsFor returns the request faults that cover a request made with token, or nil.
func (s *Server) requestFaultsFor(token string) *RequestFaults {
	s.mu.Lock()
	defer s.mu.Unlock()
	if all := s.requestFaults[""]; all != nil {
		return all
	}
	if token == "" {
		return nil
	}
	return s.requestFaults[requestFaultScope(token)]
}

// requestFaultScope maps the user, service principal and guest tokens of a test to one scope,
// the same way they map to one fake workspace.
func requestFaultScope(token string) string {
	if token == "" {
		return ""
	}
	return workspaceKeyForToken(token)
}

// selfFaultEndpoints are the endpoints through which a test kills, fails or interleaves requests
// itself (kill_after.py, fault.py, hook.py). An extra fault would shift or mask its own.
var selfFaultEndpoints = []string{"/__testserver/kill", "/__testserver/fault", "/__testserver/hook"}

// next records a request and returns the fault kind to inject into it, or "" for none.
func (f *RequestFaults) next(method string, u *url.URL, headers http.Header) string {
	if f == nil {
		return ""
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	path := u.Path
	// Scripts set up kill and fault rules through these; they are not CLI traffic.
	if strings.HasPrefix(path, "/__testserver/") {
		f.noteSelfFault(path)
		return ""
	}
	if headers.Get(NoFaultHeader) != "" {
		return ""
	}
	key := method + " " + path
	if f.key != nil {
		key = f.key(method, path, u.Query())
	}
	f.keys = append(f.keys, key)
	if f.planned == nil || f.fired != nil || !f.pattern.MatchString(key) {
		return ""
	}
	f.matched++
	if f.matched != f.planned.Occurrence {
		return ""
	}
	f.fired = &FiredRequestFault{RequestFault: *f.planned, Key: key, Method: method, Path: path}
	return f.planned.Kind
}

// SetKey sets how requests are named in Keys and matched against RequestFault.Request. The
// default is "METHOD /path"; tests replace the ids in the path that differ from run to run, and
// add the query values that name the object, so a key names the same request in every run.
func (f *RequestFaults) SetKey(key func(method, path string, query url.Values) string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.key = key
}

// Set makes the server fail the request fault selects. Requests to /__testserver/ endpoints and
// requests marked with NoFaultHeader are never failed.
func (f *RequestFaults) Set(fault RequestFault) error {
	if fault.Request == "" {
		return errors.New("request fault: request must not be empty")
	}
	if fault.Occurrence < 1 {
		return fmt.Errorf("request fault: occurrence must be at least 1, got %d", fault.Occurrence)
	}
	if !slices.Contains(RequestFaultKinds, fault.Kind) {
		return fmt.Errorf("request fault: unknown kind %q, expected one of %s", fault.Kind, strings.Join(RequestFaultKinds, ", "))
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.planned = &fault
	f.pattern = compileRequestPattern(fault.Request)
	return nil
}

// Keys returns the keys of the requests received, in order, not counting requests to
// /__testserver/ endpoints or requests marked with NoFaultHeader.
func (f *RequestFaults) Keys() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.keys)
}

// NoteTestserverRequest records a request to a /__testserver/ route that reached a proxy in front
// of the testserver and did not get forwarded, such as POST /__testserver/fault, which the proxy
// answers itself: the test still fails requests itself.
func (f *RequestFaults) NoteTestserverRequest(path string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.noteSelfFault(path)
}

func (f *RequestFaults) noteSelfFault(path string) {
	if slices.Contains(selfFaultEndpoints, path) {
		f.selfFaulted = true
	}
}

// SelfFaulted reports whether the test called one of selfFaultEndpoints, as kill_after.py and
// fault.py do. Such a test fails requests itself, and an extra fault would shift or mask them.
func (f *RequestFaults) SelfFaulted() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.selfFaulted
}

// Fired returns the request the fault set with Set was injected into, or nil if no request
// matched it.
func (f *RequestFaults) Fired() *FiredRequestFault {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.fired
}

// faultRunsHandler reports whether the handler applies the request before the fault is injected.
func faultRunsHandler(kind string) bool {
	return strings.HasSuffix(kind, "-after")
}

// writeRequestFault sends the fault of the given kind instead of resp, the handler's response for
// the kinds that run it.
func (s *Server) writeRequestFault(w http.ResponseWriter, request *Request, kind string, resp EncodedResponse) {
	switch kind {
	case FaultInternalErrorLate, FaultBadGatewayLate, FaultUnavailableLate, FaultGatewayTimeoutLate:
		s.writeResponse(w, request, faultStatusResponses[strings.TrimSuffix(kind, "-after")])
	case FaultReset, FaultResetLate:
		s.notifyResponse(request, EncodedResponse{})
		if err := ResetConnection(w); err != nil {
			s.t.Errorf("request fault: %s", err)
		}
	case FaultTruncatedLate:
		if !responseHasBody(request.Method, resp.StatusCode) {
			// The client would not read the body, so cut the connection instead.
			s.writeRequestFault(w, request, FaultResetLate, resp)
			return
		}
		s.notifyResponse(request, EncodedResponse{})
		if err := WriteTruncated(w, resp.StatusCode, resp.Headers, resp.Body); err != nil {
			s.t.Errorf("request fault: %s", err)
		}
	default:
		s.writeResponse(w, request, faultStatusResponses[kind])
	}
}

// responseHasBody reports whether an HTTP client reads a body for this response.
func responseHasBody(method string, status int) bool {
	return method != http.MethodHead && status != http.StatusNoContent && status != http.StatusNotModified
}

// ResetConnection closes the client connection of w with RST instead of FIN, so the client reads
// "connection reset by peer" ("forcibly closed by the remote host" on Windows).
func ResetConnection(w http.ResponseWriter) error {
	conn, err := hijack(w)
	if err != nil {
		return err
	}
	if tcp, ok := conn.(*net.TCPConn); ok {
		_ = tcp.SetLinger(0)
	}
	return conn.Close()
}

// WriteTruncated sends a response with status and headers and the first half of body, promising
// one byte more than body, and closes the connection, so the client reads "unexpected EOF" in the
// body.
func WriteTruncated(w http.ResponseWriter, status int, headers http.Header, body []byte) error {
	conn, err := hijack(w)
	if err != nil {
		return err
	}
	defer conn.Close()
	var head strings.Builder
	fmt.Fprintf(&head, "HTTP/1.1 %d %s\r\n", status, http.StatusText(status))
	for key, values := range headers {
		if http.CanonicalHeaderKey(key) == "Content-Length" {
			continue
		}
		for _, value := range values {
			fmt.Fprintf(&head, "%s: %s\r\n", key, value)
		}
	}
	head.WriteString("Content-Length: " + strconv.Itoa(len(body)+1) + "\r\n\r\n")
	_, err = conn.Write(append([]byte(head.String()), body[:len(body)/2]...))
	return err
}

func hijack(w http.ResponseWriter) (net.Conn, error) {
	hijacker, ok := w.(http.Hijacker)
	if !ok {
		return nil, errors.New("the response writer does not support hijacking")
	}
	conn, _, err := hijacker.Hijack()
	if err != nil {
		return nil, fmt.Errorf("hijack failed: %w", err)
	}
	return conn, nil
}

// MatchesRequestPattern reports whether key, a "METHOD /path" request key, matches pattern, in
// which "*" matches within a path segment and "**" across segments.
func MatchesRequestPattern(pattern, key string) bool {
	return compileRequestPattern(pattern).MatchString(key)
}
