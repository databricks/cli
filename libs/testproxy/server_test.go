package testproxy

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/httpclient"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestProxyUsesHealthCheckedTransport(t *testing.T) {
	server := testserver.New(t)
	upstream := &config.Config{Host: server.URL, Token: "token"}
	New(t, upstream)
	assert.Same(t, httptransport.HealthChecked(false), upstream.HTTPTransport)
}

// newCountingUpstream starts an upstream whose /api/2.0/x handler counts its calls.
func newCountingUpstream(t *testing.T, handler http.HandlerFunc) (*config.Config, *atomic.Int32) {
	var calls atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/api/2.0/x", func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		handler(w, r)
	})
	upstream := httptest.NewServer(mux)
	t.Cleanup(upstream.Close)
	return &config.Config{Host: upstream.URL, Token: "token"}, &calls
}

// callThroughProxy sends a POST: net/http itself repeats an idempotent request that fails on a
// reused connection, as it does without the proxy, and that is not what these tests check.
func callThroughProxy(proxy *ProxyServer) (int, error) {
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	resp, err := client.Post(proxy.URL+"/api/2.0/x", "application/json", strings.NewReader("{}"))
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	_, err = io.ReadAll(resp.Body)
	return resp.StatusCode, err
}

func TestProxyForwardsRetriableStatusWithoutRetrying(t *testing.T) {
	for _, status := range []int{http.StatusTooManyRequests, http.StatusServiceUnavailable, http.StatusGatewayTimeout} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			upstream, calls := newCountingUpstream(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(status)
				_, _ = w.Write([]byte(`{"error_code": "TEMPORARILY_UNAVAILABLE", "message": "deadline exceeded"}`))
			})
			proxy := New(t, upstream)

			got, err := callThroughProxy(proxy)
			require.NoError(t, err)
			assert.Equal(t, status, got)
			assert.Equal(t, int32(1), calls.Load())
		})
	}
}

func TestProxyForwardsConnectionResetWithoutRetrying(t *testing.T) {
	upstream, calls := newCountingUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		conn, _, err := w.(http.Hijacker).Hijack()
		if !assert.NoError(t, err) {
			return
		}
		_ = conn.(*net.TCPConn).SetLinger(0)
		_ = conn.Close()
	})
	var noResponse atomic.Int32
	proxy := New(t, upstream)
	proxy.ResponseCallback = func(_ *testserver.Request, response *testserver.EncodedResponse) {
		if response.StatusCode == 0 {
			noResponse.Add(1)
		}
	}

	_, err := callThroughProxy(proxy)
	require.Error(t, err)
	assert.Equal(t, int32(1), calls.Load())
	assert.Equal(t, int32(1), noResponse.Load())
}

func TestProxyForwardsTruncatedBodyWithoutRetrying(t *testing.T) {
	upstream, calls := newCountingUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		// Read the request first: with it unread, the server resets the connection on close.
		_, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Length", "100")
		_, _ = w.Write([]byte(`{"id":`))
	})
	proxy := New(t, upstream)

	_, err := callThroughProxy(proxy)
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
	assert.Equal(t, int32(1), calls.Load())
}

func TestProxyTruncatedBodyKeepsUpstreamStatus(t *testing.T) {
	upstream, calls := newCountingUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Length", "100")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error_code":`))
	})
	proxy := New(t, upstream)

	got, err := callThroughProxy(proxy)
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
	assert.Equal(t, http.StatusServiceUnavailable, got)
	assert.Equal(t, int32(1), calls.Load())
}

func sendProxyRequest(testingT *testing.T, proxy *ProxyServer, method, path, token, body string) testserver.EncodedResponse {
	testingT.Helper()
	request, err := http.NewRequestWithContext(testingT.Context(), method, proxy.URL+path, strings.NewReader(body))
	require.NoError(testingT, err)
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	require.NoError(testingT, err)
	defer response.Body.Close()
	responseBody, err := io.ReadAll(response.Body)
	require.NoError(testingT, err)
	return testserver.EncodedResponse{StatusCode: response.StatusCode, Headers: response.Header, Body: responseBody}
}

func registerProxyFault(testingT *testing.T, proxy *ProxyServer, token string, rule map[string]any) {
	testingT.Helper()
	body, err := json.Marshal(rule)
	require.NoError(testingT, err)
	response := sendProxyRequest(testingT, proxy, http.MethodPost, "/__testserver/fault", token, string(body))
	require.Equal(testingT, http.StatusOK, response.StatusCode)
	require.Empty(testingT, response.Body)
}

func TestProxyFaultRegistrationStaysLocal(testingT *testing.T) {
	for _, testCase := range []struct {
		name   string
		body   string
		status int
	}{
		{
			name:   "valid",
			body:   `{"pattern":"POST /api/2.0/x","status_code":503,"times":1}`,
			status: http.StatusOK,
		},
		{
			name:   "invalid JSON",
			body:   "{",
			status: http.StatusBadRequest,
		},
	} {
		testingT.Run(testCase.name, func(testingT *testing.T) {
			upstream, calls := newCountingUpstream(testingT, func(writer http.ResponseWriter, request *http.Request) {
				testingT.Error("registration must not reach upstream")
			})
			proxy := New(testingT, upstream)
			requests := make(chan string, 2)
			responses := make(chan testserver.EncodedResponse, 2)
			proxy.RequestCallback = func(request *testserver.Request) {
				requests <- request.Token
			}
			proxy.ResponseCallback = func(request *testserver.Request, response *testserver.EncodedResponse) {
				responses <- *response
			}
			response := sendProxyRequest(testingT, proxy, http.MethodPost, "/__testserver/fault", "caller", testCase.body)
			assert.Equal(testingT, testCase.status, response.StatusCode)
			if testCase.status == http.StatusBadRequest {
				assert.JSONEq(testingT, `{"error":"unexpected end of JSON input"}`, string(response.Body))
				assert.Equal(testingT, "application/json", response.Headers.Get("Content-Type"))
			} else {
				assert.Empty(testingT, response.Body)
			}
			assert.Equal(testingT, "caller", <-requests)
			callbackResponse := <-responses
			assert.Equal(testingT, response.StatusCode, callbackResponse.StatusCode)
			assert.Equal(testingT, response.Body, callbackResponse.Body)
			assert.Empty(testingT, requests)
			assert.Empty(testingT, responses)
			assert.Zero(testingT, calls.Load())
		})
	}
}

func TestProxyFaultMatchingAndCounters(testingT *testing.T) {
	for _, afterHandler := range []bool{false, true} {
		testingT.Run(fmt.Sprintf("after_handler=%t", afterHandler), func(testingT *testing.T) {
			upstream, calls := newCountingUpstream(testingT, func(writer http.ResponseWriter, request *http.Request) {
				_, _ = writer.Write([]byte(`{"applied":true}`))
			})
			proxy := New(testingT, upstream)
			registerProxyFault(testingT, proxy, "caller", map[string]any{
				"pattern":       "POST /api/2.0/*",
				"status_code":   http.StatusServiceUnavailable,
				"body":          `{"error_code":"INJECTED"}`,
				"offset":        1,
				"times":         2,
				"after_handler": afterHandler,
				"body_contains": "intended",
			})
			requests := make(chan string, 10)
			responses := make(chan testserver.EncodedResponse, 10)
			proxy.RequestCallback = func(request *testserver.Request) {
				requests <- request.Token
			}
			proxy.ResponseCallback = func(request *testserver.Request, response *testserver.EncodedResponse) {
				responses <- *response
			}
			for _, testCase := range []struct {
				token  string
				body   string
				status int
			}{
				{
					token:  "other",
					body:   `{"value":"intended"}`,
					status: http.StatusOK,
				},
				{
					token:  "caller",
					body:   `{"value":"other"}`,
					status: http.StatusOK,
				},
				{
					token:  "caller",
					body:   `{"value":"intended"}`,
					status: http.StatusOK,
				},
				{
					token:  "caller",
					body:   `{"value":"intended"}`,
					status: http.StatusServiceUnavailable,
				},
				{
					token:  "caller",
					body:   `{"value":"intended"}`,
					status: http.StatusServiceUnavailable,
				},
				{
					token:  "caller",
					body:   `{"value":"intended"}`,
					status: http.StatusOK,
				},
			} {
				response := sendProxyRequest(testingT, proxy, http.MethodPost, "/api/2.0/x", testCase.token, testCase.body)
				assert.Equal(testingT, testCase.status, response.StatusCode)
				assert.Equal(testingT, testCase.token, <-requests)
				callbackResponse := <-responses
				assert.Equal(testingT, response.StatusCode, callbackResponse.StatusCode)
				assert.Equal(testingT, response.Body, callbackResponse.Body)
			}
			wantCalls := int32(4)
			if afterHandler {
				wantCalls = 6
			}
			assert.Equal(testingT, wantCalls, calls.Load())
			assert.Empty(testingT, requests)
			assert.Empty(testingT, responses)
		})
	}
}

func TestProxyFaultResponseFidelity(testingT *testing.T) {
	for _, upstreamStatus := range []int{http.StatusOK, http.StatusForbidden} {
		testingT.Run(strconv.Itoa(upstreamStatus), func(testingT *testing.T) {
			var compressed bytes.Buffer
			compressor := gzip.NewWriter(&compressed)
			_, err := compressor.Write([]byte(`{"message":"a much longer upstream response"}`))
			require.NoError(testingT, err)
			require.NoError(testingT, compressor.Close())
			upstream, calls := newCountingUpstream(testingT, func(writer http.ResponseWriter, request *http.Request) {
				writer.Header().Set("Content-Encoding", "gzip")
				writer.Header().Set("Content-Length", strconv.Itoa(compressed.Len()))
				writer.Header().Set("Content-Type", "application/json")
				writer.Header().Set("X-Databricks-Org-Id", "123")
				writer.WriteHeader(upstreamStatus)
				_, _ = writer.Write(compressed.Bytes())
			})
			proxy := New(testingT, upstream)
			const injectedBody = `{"error_code":"INJECTED"}`
			registerProxyFault(testingT, proxy, "caller", map[string]any{
				"pattern":       "POST /api/2.0/x",
				"status_code":   http.StatusGatewayTimeout,
				"body":          injectedBody,
				"times":         1,
				"after_handler": true,
			})
			responses := make(chan testserver.EncodedResponse, 1)
			proxy.ResponseCallback = func(request *testserver.Request, response *testserver.EncodedResponse) {
				responses <- *response
			}
			response := sendProxyRequest(testingT, proxy, http.MethodPost, "/api/2.0/x", "caller", "{}")
			assert.Equal(testingT, http.StatusGatewayTimeout, response.StatusCode)
			assert.Equal(testingT, injectedBody, string(response.Body))
			assert.Equal(testingT, "application/json", response.Headers.Get("Content-Type"))
			assert.Empty(testingT, response.Headers.Get("Content-Encoding"))
			assert.Empty(testingT, response.Headers.Get("X-Databricks-Org-Id"))
			assert.Equal(testingT, strconv.Itoa(len(injectedBody)), response.Headers.Get("Content-Length"))
			callbackResponse := <-responses
			assert.Equal(testingT, response.StatusCode, callbackResponse.StatusCode)
			assert.Equal(testingT, response.Body, callbackResponse.Body)
			assert.Equal(testingT, "application/json", callbackResponse.Headers.Get("Content-Type"))
			assert.Equal(testingT, int32(1), calls.Load())
		})
	}
}

func TestProxyNoFaultResponseFidelity(testingT *testing.T) {
	const requestBody = `{"value":9007199254740993}`
	const responseBody = "{ \"value\": 9007199254740993 }\n"
	upstream, calls := newCountingUpstream(testingT, func(writer http.ResponseWriter, request *http.Request) {
		body, err := io.ReadAll(request.Body)
		assert.NoError(testingT, err)
		assert.Equal(testingT, requestBody, string(body))
		assert.Equal(testingT, "Bearer token", request.Header.Get("Authorization"))
		assert.Equal(testingT, "query", request.URL.Query().Get("value"))
		writer.Header().Set("X-Databricks-Org-Id", "123")
		writer.Header().Set("X-Unforwarded", "private")
		_, _ = writer.Write([]byte(responseBody))
	})
	proxy := New(testingT, upstream)
	responses := make(chan testserver.EncodedResponse, 1)
	proxy.ResponseCallback = func(request *testserver.Request, response *testserver.EncodedResponse) {
		responses <- *response
	}
	response := sendProxyRequest(testingT, proxy, http.MethodPost, "/api/2.0/x?value=query", "caller", requestBody)
	assert.Equal(testingT, http.StatusOK, response.StatusCode)
	assert.Equal(testingT, responseBody, string(response.Body))
	assert.Equal(testingT, "123", response.Headers.Get("X-Databricks-Org-Id"))
	assert.Empty(testingT, response.Headers.Get("X-Unforwarded"))
	callbackResponse := <-responses
	assert.Equal(testingT, response.StatusCode, callbackResponse.StatusCode)
	assert.Equal(testingT, response.Body, callbackResponse.Body)
	assert.Equal(testingT, int32(1), calls.Load())
}

func TestProxyAfterHandlerFaultSDKRetryKeepsOriginalCAS(testingT *testing.T) {
	server := testserver.New(testingT)
	var mutex sync.Mutex
	var requests []string
	etag := "original-etag"
	mutations := 0
	server.Handle(http.MethodPatch, "/api/2.0/x", func(request testserver.Request) any {
		mutex.Lock()
		defer mutex.Unlock()
		requests = append(requests, string(request.Body))
		var payload struct {
			Etag string `json:"etag"`
		}
		if err := json.Unmarshal(request.Body, &payload); err != nil {
			return testserver.Response{StatusCode: http.StatusBadRequest, Body: map[string]string{"message": err.Error()}}
		}
		if payload.Etag != etag {
			return testserver.Response{StatusCode: http.StatusConflict, Body: map[string]string{"error_code": "ABORTED", "message": "etag mismatch"}}
		}
		etag = "applied-etag"
		mutations++
		return map[string]string{"etag": etag}
	})
	proxy := New(testingT, &config.Config{Host: server.URL, Token: "token"})
	registerProxyFault(testingT, proxy, "caller", map[string]any{
		"pattern":       "PATCH /api/2.0/x",
		"status_code":   http.StatusServiceUnavailable,
		"body":          `{"error_code":"UNAVAILABLE","message":"Fault injected by test."}`,
		"times":         1,
		"after_handler": true,
	})
	clientConfig, err := config.HTTPClientConfigFromConfig(&config.Config{Host: proxy.URL, Token: "caller"})
	require.NoError(testingT, err)
	client := httpclient.NewApiClient(clientConfig)
	responses := make(chan int, 3)
	proxy.ResponseCallback = func(request *testserver.Request, response *testserver.EncodedResponse) {
		if request.Method == http.MethodPatch {
			responses <- response.StatusCode
		}
	}
	const payload = `{"etag":"original-etag","value":"intended"}`
	err = client.Do(testingT.Context(), http.MethodPatch, "/api/2.0/x", httpclient.WithRequestData([]byte(payload)))
	require.ErrorIs(testingT, err, apierr.ErrAborted)
	assert.Equal(testingT, http.StatusServiceUnavailable, <-responses)
	assert.Equal(testingT, http.StatusConflict, <-responses)
	assert.Empty(testingT, responses)
	mutex.Lock()
	defer mutex.Unlock()
	assert.Equal(testingT, []string{payload, payload}, requests)
	assert.Equal(testingT, 1, mutations)
	assert.Equal(testingT, "applied-etag", etag)
}

// resourceInterceptor fails every request of one bundle resource with kind.
type resourceInterceptor struct {
	resource  string
	kind      string
	responded []int
}

func (i *resourceInterceptor) FaultKind(r testserver.RecordedRequest) string {
	if r.Resource == i.resource {
		return i.kind
	}
	return ""
}

func (i *resourceInterceptor) Responded(r testserver.RecordedRequest) {
	i.responded = append(i.responded, r.Status)
}

// The interrupted invariant suites pick the requests to fail by the resource header, through the
// same interceptor as on the fake server. A "-after" fault reaches upstream; the other kinds don't.
func TestProxyRequestFaultsInterceptByResource(t *testing.T) {
	for _, tc := range []struct {
		kind string
		// status is what the client gets, 0 for a failed connection or body.
		status int
		// upstream reports whether the request reached upstream.
		upstream bool
	}{
		{
			kind:   testserver.FaultBadGateway,
			status: http.StatusBadGateway,
		},
		{
			kind:     testserver.FaultBadGatewayLate,
			status:   http.StatusBadGateway,
			upstream: true,
		},
		{
			kind: testserver.FaultReset,
		},
		{
			kind:     testserver.FaultTruncatedLate,
			upstream: true,
		},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			upstream, calls := newCountingUpstream(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"a": "long enough to cut in half"}`))
			})
			proxy := New(t, upstream)
			interceptor := &resourceInterceptor{resource: "resources.jobs.foo", kind: tc.kind}
			proxy.RequestFaults().SetInterceptor(interceptor)

			// A new connection per request, so a reset fails only its own request.
			client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
			post := func(resource string) (int, error) {
				req, err := http.NewRequest(http.MethodPost, proxy.URL+"/api/2.0/x", strings.NewReader("{}"))
				require.NoError(t, err)
				req.Header.Set(httptransport.ResourceKeyHeader, resource)
				resp, err := client.Do(req)
				if err != nil {
					return 0, err
				}
				defer resp.Body.Close()
				_, err = io.ReadAll(resp.Body)
				return resp.StatusCode, err
			}
			status, err := post("resources.jobs.bar")
			require.NoError(t, err)
			assert.Equal(t, http.StatusOK, status)

			status, err = post("resources.jobs.foo")
			if tc.status == 0 {
				assert.Error(t, err)
			} else {
				require.NoError(t, err)
				assert.Equal(t, tc.status, status)
			}

			want := int32(1)
			// Responded sees the upstream answer once per request that reached it.
			responded := []int{200}
			if tc.upstream {
				want++
				responded = append(responded, 200)
			}
			assert.Equal(t, want, calls.Load())
			requests := proxy.RequestFaults().Requests()
			require.Len(t, requests, 2)
			assert.Equal(t, "resources.jobs.foo", requests[1].Resource)
			assert.Equal(t, responded, interceptor.responded)
		})
	}
}
