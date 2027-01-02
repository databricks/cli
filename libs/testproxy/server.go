package testproxy

import (
	"bytes"
	"context"
	"errors"
	"io"
	"maps"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/httpclient"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type ProxyServer struct {
	*httptest.Server

	t testing.TB

	apiClient        *httpclient.ApiClient
	faults           *testserver.FaultRules
	requestFaults    *testserver.RequestFaults
	RequestCallback  func(request *testserver.Request)
	ResponseCallback func(request *testserver.Request, response *testserver.EncodedResponse)
}

// New creates a reverse proxy server that sits in front of the upstream
// workspace. This is useful for recording API requests and responses in
// acceptance tests.
//
// Note: We cannot directly proxy the request from a localhost URL to a real
// workspace as is. This is because auth resolution in the Databricks SDK relies
// what the URL actually looks like to determine the auth method to use.
// For example, in OAuth flows, the SDK can make requests to different Microsoft
// OAuth endpoints based on the nature of the URL.
// For reference, see:
// https://github.com/databricks/databricks-sdk-go/blob/79e4b3a6e9b0b7dcb1af9ad4025deb447b01d933/common/environment/environments.go#L57
//
// An upstream with no fields set resolves a real workspace and its auth from the
// environment; an explicit host and token point at a testserver instead.
func New(t testing.TB, upstream *config.Config) *ProxyServer {
	s := &ProxyServer{
		t:             t,
		faults:        testserver.NewFaultRules(),
		requestFaults: &testserver.RequestFaults{},
	}

	// The proxies of all tests share the transport's connection pool, so a dead connection
	// would otherwise fail requests of every test that follows (see libs/httptransport). Set
	// before the config is resolved, so the token-refresh client uses it too. With a transport
	// set, the SDK ignores skip_verify; the proxy doesn't use it.
	upstream.HTTPTransport = httptransport.HealthChecked(false)
	clientCfg, err := config.HTTPClientConfigFromConfig(upstream)
	require.NoError(t, err)
	// Forward every failure instead of retrying it, so the CLI under test sees and handles the
	// same failures as without the proxy. The SDK retries some connection errors by their
	// message regardless of ErrorRetriable, so the transport also hides their message.
	clientCfg.ErrorRetriable = func(context.Context, error) bool { return false }
	clientCfg.TransientErrors = nil
	clientCfg.Transport = noRetryTransport{base: upstream.HTTPTransport}
	// The CLI under test applies its own rate limit; a second one here only adds waits that
	// production doesn't have.
	clientCfg.RateLimitPerSecond = math.MaxInt32
	s.apiClient = httpclient.NewApiClient(clientCfg)

	// Set up the proxy handler as the default handler for all requests.
	server := testserver.NewLoopbackServer(t, http.HandlerFunc(s.proxyToUpstream))
	t.Cleanup(server.Close)

	s.Server = server
	return s
}

// RequestFaults returns the request faults of the proxy's requests, the same as the fake server
// keeps per test (testserver.Server.RequestFaults): a test sets a fault or an interceptor on them,
// and a "-after" fault lets the request reach upstream before failing it.
func (s *ProxyServer) RequestFaults() *testserver.RequestFaults {
	return s.requestFaults
}

func (s *ProxyServer) reqBody(r testserver.Request) any {
	// The SDK expects the query parameters to be specified in the "request body"
	// argument for GET, DELETE, and HEAD requests in the .Do method.
	if r.Method == http.MethodGet || r.Method == http.MethodDelete || r.Method == http.MethodHead {
		queryParams := make(map[string]any)
		for k, v := range r.URL.Query() {
			queryParams[k] = v[0]
		}
		return queryParams
	}

	// Otherwise, return the raw body.
	return r.Body
}

func (s *ProxyServer) proxyToUpstream(w http.ResponseWriter, r *http.Request) {
	request := testserver.NewRequest(s.t, r, nil)
	if s.RequestCallback != nil {
		s.RequestCallback(&request)
	}
	fault := s.faults.Check(request.Method, request.URL.Path, request.Token, request.Body)
	if fault != nil && !fault.AfterHandler {
		writeFault(s, w, &request, fault)
		return
	}
	if request.Method == http.MethodPost && request.URL.Path == "/__testserver/fault" {
		response := s.faults.HandleRegistration(s.t, request)
		if fault != nil {
			writeFault(s, w, &request, fault)
		} else {
			writeResponse(s, w, &request, &response)
		}
		return
	}

	kind, recorded := s.requestFaults.Next(request.Method, request.URL, r.Header, request.Body)
	if kind != "" && !testserver.FaultRunsHandler(kind) {
		s.writeRequestFault(w, &request, kind, nil)
		return
	}

	headers := make(map[string]string)
	for k, v := range r.Header {
		// Authorization headers will be set by the SDK. Do not pass them along here.
		if k == "Authorization" {
			continue
		}
		// The default HTTP client in Go sets the Accept-Encoding header to
		// "gzip". Since it is originally meant to be read by the server and
		// will be set again when the SDK makes the request to the workspace, do
		// not pass it along here.
		if k == "Accept-Encoding" {
			continue
		}
		headers[k] = v[0]
	}

	queryParams := make(map[string]any)
	for k, v := range r.URL.Query() {
		queryParams[k] = v[0]
	}

	reqBody := s.reqBody(request)
	respBody := bytes.Buffer{}

	// List of response headers to pass through to the client.
	// We can extend this code to pass all X-Databricks headers if we introduce a
	// more powerful visitor like `WithRequestHeaders` to the SDK. That is left
	// as a future exercise for now.
	includeResponseHeaders := []string{"X-Databricks-Org-Id"}
	responseHeaders := make(map[string]*string)

	visitors := []httpclient.DoOption{
		httpclient.WithRequestHeaders(headers),
		httpclient.WithQueryParameters(queryParams),
		httpclient.WithRequestData(reqBody),
		httpclient.WithResponseUnmarshal(&respBody),
	}

	for _, header := range includeResponseHeaders {
		responseHeaders[header] = new(string)
		visitors = append(visitors, httpclient.WithResponseHeader(header, responseHeaders[header]))
	}

	err := s.apiClient.Do(s.t.Context(), r.Method, r.URL.Path,
		visitors...,
	)
	if fault != nil {
		writeFault(s, w, &request, fault)
		return
	}

	var encodedResponse *testserver.EncodedResponse

	// API errors from the SDK are of type [apierr.APIError]. Forward the raw
	// response bytes verbatim — including any error details — so callers see
	// exactly what the workspace returned. Re-marshaling from the parsed
	// APIError would drop fields the SDK doesn't surface (e.g. metadata in
	// details[]) and silently break callers that inspect them.
	if apiErr, ok := errors.AsType[*apierr.APIError](err); ok {
		rw := apiErr.ResponseWrapper
		if rw == nil {
			// The SDK populates ResponseWrapper for every APIError produced
			// from a real HTTP response. If this ever fires the SDK changed
			// shape and we need to revisit how we forward error bodies.
			panic("apierr.APIError has no ResponseWrapper")
		}
		encodedResponse = &testserver.EncodedResponse{
			StatusCode: rw.Response.StatusCode,
			Body:       rw.DebugBytes,
		}
		// Visitors registered via WithResponseHeader are not invoked when
		// the SDK returns an error, so populate the include list directly
		// from the original response headers.
		for _, header := range includeResponseHeaders {
			if v := rw.Response.Header.Get(header); v != "" {
				*responseHeaders[header] = v
			}
		}
	}

	// The upstream connection failed before a response, or the response body failed mid-read.
	// Fail the client's connection or cut its body short the same way.
	if encodedResponse == nil && err != nil {
		if _, ok := errors.AsType[*upstreamConnError](err); ok {
			s.t.Logf("testproxy: upstream connection failed, resetting the client connection: %s", err)
			s.requestFaults.Responded(recorded, testserver.EncodedResponse{})
			s.notifyNoResponse(&request)
			s.resetConnection(w)
			return
		}
		if bodyErr, ok := errors.AsType[*upstreamBodyError](err); ok {
			s.t.Logf("testproxy: upstream response body cut short, truncating the client response: %s", err)
			s.requestFaults.Responded(recorded, testserver.EncodedResponse{})
			s.notifyNoResponse(&request)
			s.truncateResponse(w, bodyErr.status)
			return
		}
	}

	// Something else went wrong.
	if encodedResponse == nil && err != nil {
		encodedResponse = &testserver.EncodedResponse{
			StatusCode: 500,
			Body:       []byte(err.Error()),
		}
	}

	// Successful response
	if encodedResponse == nil {
		encodedResponse = &testserver.EncodedResponse{
			StatusCode: 200,
			Body:       respBody.Bytes(),
		}
	}

	s.requestFaults.Responded(recorded, *encodedResponse)
	if kind != "" {
		s.writeRequestFault(w, &request, kind, encodedResponse)
		return
	}

	// Send response to client.
	if len(responseHeaders) > 0 {
		for k, v := range responseHeaders {
			w.Header()[k] = []string{*v}
		}
	}

	writeResponse(s, w, &request, encodedResponse)
}

func writeFault(proxy *ProxyServer, writer http.ResponseWriter, request *testserver.Request, fault *testserver.FaultRule) {
	writeResponse(proxy, writer, request, &testserver.EncodedResponse{
		StatusCode: fault.StatusCode,
		Body:       []byte(fault.Body),
		Headers:    http.Header{"Content-Type": {"application/json"}},
	})
}

func writeResponse(proxy *ProxyServer, writer http.ResponseWriter, request *testserver.Request, response *testserver.EncodedResponse) {
	maps.Copy(writer.Header(), response.Headers)
	writer.WriteHeader(response.StatusCode)
	_, err := writer.Write(response.Body)
	assert.NoError(proxy.t, err)

	if proxy.ResponseCallback != nil {
		proxy.ResponseCallback(request, response)
	}
}

// writeRequestFault answers request with the fault of the given kind instead of resp, the upstream
// response for the kinds that forward the request first.
func (s *ProxyServer) writeRequestFault(w http.ResponseWriter, request *testserver.Request, kind string, resp *testserver.EncodedResponse) {
	switch kind {
	case testserver.FaultReset, testserver.FaultResetLate:
		s.notifyNoResponse(request)
		s.resetConnection(w)
	case testserver.FaultTruncatedLate:
		s.notifyNoResponse(request)
		// The client would read no body to find cut, so cut the connection instead, as the fake does.
		// A successful upstream response reaches here as a 200, so only HEAD has no body.
		if request.Method == http.MethodHead {
			s.resetConnection(w)
			return
		}
		if err := testserver.WriteTruncated(w, resp.StatusCode, http.Header{"Content-Type": {"application/json"}}, resp.Body); err != nil {
			s.t.Errorf("testproxy: %s", err)
		}
	default:
		response := testserver.FaultStatusResponse(kind)
		writeResponse(s, w, request, &response)
	}
}

// noRetryTransport hides the message of a connection failure, because the SDK retries a request
// whose error says e.g. "connection reset by peer". Other errors pass through, so the client sees
// them as upstream returned them, e.g. an HTTP/2 stream error on a create that the CLI recovers from.
type noRetryTransport struct {
	base http.RoundTripper
}

func (t noRetryTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := t.base.RoundTrip(r)
	if err != nil {
		if _, ok := errors.AsType[*net.OpError](err); ok && !isContextError(err) {
			return nil, &upstreamConnError{err: err}
		}
		return resp, err
	}
	resp.Body = &upstreamBody{ReadCloser: resp.Body, status: resp.StatusCode}
	return resp, nil
}

func isContextError(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

type upstreamConnError struct {
	err error
}

func (e *upstreamConnError) Error() string {
	return "upstream connection failed"
}

func (e *upstreamConnError) Unwrap() error {
	return e.err
}

// upstreamBody reports a failed body read as upstreamBodyError, which keeps the upstream status
// so the truncated client response can repeat it.
type upstreamBody struct {
	io.ReadCloser
	status int
}

func (b *upstreamBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err == nil || errors.Is(err, io.EOF) || isContextError(err) {
		return n, err
	}
	return n, &upstreamBodyError{status: b.status, err: err}
}

type upstreamBodyError struct {
	status int
	err    error
}

func (e *upstreamBodyError) Error() string {
	return "upstream response body cut short"
}

func (e *upstreamBodyError) Unwrap() error {
	return e.err
}

// notifyNoResponse reports a request the client got no response to, as status 0.
func (s *ProxyServer) notifyNoResponse(request *testserver.Request) {
	if s.ResponseCallback != nil {
		s.ResponseCallback(request, &testserver.EncodedResponse{})
	}
}

// resetConnection closes the client connection with RST, so the client reads
// "connection reset by peer".
func (s *ProxyServer) resetConnection(w http.ResponseWriter) {
	if err := testserver.ResetConnection(w); err != nil {
		s.t.Errorf("testproxy: %s", err)
	}
}

// truncateResponse promises a body with the upstream status and closes the connection before
// sending it, so the client reads "unexpected EOF".
func (s *ProxyServer) truncateResponse(w http.ResponseWriter, status int) {
	if err := testserver.WriteTruncated(w, status, http.Header{"Content-Type": {"application/json"}}, nil); err != nil {
		s.t.Errorf("testproxy: %s", err)
	}
}
