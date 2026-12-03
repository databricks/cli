package cmdparity

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/databricks/cli/libs/testserver"
)

// hostMetadataPath is where the classic SDK reads host metadata while it resolves the config.
const hostMetadataPath = "/.well-known/databricks-config"

// workspaceID is the workspace ID that the host metadata gives, so requests carry the
// workspace routing header that a real host makes the CLI send.
const workspaceID = "1234567890"

// recordedRequest is a request as the server read it off the wire.
type recordedRequest struct {
	method string
	// target is the request target as sent: the path with its escaping and the raw query.
	target           string
	host             string
	header           http.Header
	contentLength    int64
	transferEncoding []string
	body             []byte
}

// reply is a response that the server sends.
type reply struct {
	status int
	body   []byte
}

// recorder is an httptest server that records each request of a run and answers the n-th API
// request of the run with respond(n), counting from 0. It answers host metadata requests
// itself.
type recorder struct {
	server *httptest.Server

	mu       sync.Mutex
	requests []recordedRequest
	respond  func(n int) reply
	apiCalls int
}

func newRecorder(t *testing.T) *recorder {
	r := &recorder{}
	r.server = httptest.NewServer(http.HandlerFunc(r.serve))
	t.Cleanup(r.server.Close)
	return r
}

// start forgets the requests of the previous run and answers the next run's API requests
// with respond.
func (r *recorder) start(respond func(n int) reply) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.requests = nil
	r.apiCalls = 0
	r.respond = respond
}

// recorded returns the requests of the current run.
func (r *recorder) recorded() []recordedRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.requests
}

func (r *recorder) serve(w http.ResponseWriter, req *http.Request) {
	// A port watcher on the machine can probe the server; the probe is no request of a run.
	if testserver.IsLocalhostProbe(req) {
		return
	}
	body, err := io.ReadAll(req.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	r.mu.Lock()
	// Both runs of a case send to the same recorder, whose port differs on every test run.
	host := req.Host
	if host == r.server.Listener.Addr().String() {
		host = "[recorder]"
	}
	r.requests = append(r.requests, recordedRequest{
		method:           req.Method,
		target:           req.RequestURI,
		host:             host,
		header:           req.Header.Clone(),
		contentLength:    req.ContentLength,
		transferEncoding: req.TransferEncoding,
		body:             body,
	})
	var rep reply
	if req.URL.Path == hostMetadataPath {
		rep = reply{status: http.StatusOK, body: []byte(`{"oidc_endpoint":"` + r.server.URL + `/oidc","workspace_id":"` + workspaceID + `"}`)}
	} else if r.respond != nil {
		rep = r.respond(r.apiCalls)
		r.apiCalls++
	} else {
		rep = reply{status: http.StatusInternalServerError, body: []byte(`{"message":"no run is in progress"}`)}
	}
	r.mu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(rep.status)
	_, _ = w.Write(rep.body)
}
