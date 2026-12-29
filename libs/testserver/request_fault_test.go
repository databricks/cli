package testserver_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/cli/libs/testserver"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newCountingServer returns a server whose handler counts the requests it applied.
func newCountingServer(t *testing.T) (*testserver.Server, *int) {
	s := testserver.New(t)
	return s, countThings(s)
}

// countThings adds the handler of newCountingServer to s and returns its count.
func countThings(s *testserver.Server) *int {
	applied := 0
	s.Handle("POST", "/api/2.0/things", func(req testserver.Request) any {
		applied++
		return map[string]string{"id": "thing-with-a-long-enough-id"}
	})
	return &applied
}

// thingFault fails the occurrence-th POST /api/2.0/things.
func thingFault(occurrence int, kind string) testserver.RequestFault {
	return testserver.RequestFault{Request: "POST /api/2.0/things", Occurrence: occurrence, Kind: kind}
}

// postThing returns the status of the response, after reading its body.
func postThing(s *testserver.Server) (int, error) {
	// A fresh connection per request, so a fault on one does not affect the next.
	return postThingWith(&http.Client{Transport: &http.Transport{DisableKeepAlives: true}}, s)
}

// postThingWith is postThing with client.
func postThingWith(client *http.Client, s *testserver.Server) (int, error) {
	resp, err := client.Post(s.URL+"/api/2.0/things", "application/json", strings.NewReader("{}"))
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	_, err = io.ReadAll(resp.Body)
	return resp.StatusCode, err
}

func TestRequestFaultStatusKinds(t *testing.T) {
	for kind, wantStatus := range map[string]int{
		testserver.FaultTooManyRequests:    429,
		testserver.FaultInternalError:      500,
		testserver.FaultInternalErrorLate:  500,
		testserver.FaultBadGateway:         502,
		testserver.FaultBadGatewayLate:     502,
		testserver.FaultUnavailable:        503,
		testserver.FaultUnavailableLate:    503,
		testserver.FaultGatewayTimeout:     504,
		testserver.FaultGatewayTimeoutLate: 504,
	} {
		t.Run(kind, func(t *testing.T) {
			s, applied := newCountingServer(t)
			require.NoError(t, s.RequestFaults("").Set(thingFault(2, kind)))

			status, err := postThing(s)
			require.NoError(t, err)
			assert.Equal(t, 200, status)

			status, err = postThing(s)
			require.NoError(t, err)
			assert.Equal(t, wantStatus, status)

			status, err = postThing(s)
			require.NoError(t, err)
			assert.Equal(t, 200, status)

			// Only the -after kinds let the handler apply the failed request.
			wantApplied := 2
			if strings.HasSuffix(kind, "-after") {
				wantApplied = 3
			}
			assert.Equal(t, wantApplied, *applied)
			assert.Len(t, s.RequestFaults("").Keys(), 3)
			assert.Equal(t, &testserver.FiredRequestFault{
				RequestFault: thingFault(2, kind),
				Key:          "POST /api/2.0/things",
				Method:       "POST",
				Path:         "/api/2.0/things",
			}, s.RequestFaults("").Fired())
		})
	}
}

func TestRequestFaultConnectionKinds(t *testing.T) {
	// A reset reads "connection reset by peer" on Unix and "forcibly closed by the remote host" on
	// Windows. Depending on timing, it surfaces as EOF when the client had not started reading.
	const resetErr = "connection reset by peer|forcibly closed by the remote host|EOF"
	for kind, wantErr := range map[string]string{
		testserver.FaultReset:         resetErr,
		testserver.FaultResetLate:     resetErr,
		testserver.FaultTruncatedLate: "unexpected EOF",
	} {
		t.Run(kind, func(t *testing.T) {
			s, applied := newCountingServer(t)
			require.NoError(t, s.RequestFaults("").Set(thingFault(1, kind)))

			_, err := postThing(s)
			require.Error(t, err)
			assert.Regexp(t, wantErr, err.Error())

			status, err := postThing(s)
			require.NoError(t, err)
			assert.Equal(t, 200, status)

			wantApplied := 1
			if kind != testserver.FaultReset {
				wantApplied = 2
			}
			assert.Equal(t, wantApplied, *applied)
		})
	}
}

func TestRequestFaultConnectionKindsInMemory(t *testing.T) {
	for kind, wantErr := range map[string]string{
		testserver.FaultReset:         "connection reset by peer",
		testserver.FaultResetLate:     "connection reset by peer",
		testserver.FaultTruncatedLate: "unexpected EOF",
	} {
		t.Run(kind, func(t *testing.T) {
			s := testserver.NewInMemory(t)
			applied := countThings(s)
			require.NoError(t, s.RequestFaults("").Set(thingFault(1, kind)))
			client := &http.Client{Transport: s.RoundTripper()}

			_, err := postThingWith(client, s)
			require.Error(t, err)
			assert.Contains(t, err.Error(), wantErr)

			status, err := postThingWith(client, s)
			require.NoError(t, err)
			assert.Equal(t, 200, status)

			wantApplied := 1
			if kind != testserver.FaultReset {
				wantApplied = 2
			}
			assert.Equal(t, wantApplied, *applied)
		})
	}
}

func TestRequestFaultSkipsTestserverEndpoints(t *testing.T) {
	s, _ := newCountingServer(t)
	require.NoError(t, s.RequestFaults("").Set(thingFault(1, testserver.FaultUnavailable)))

	resp, err := http.Post(s.URL+"/__testserver/kill", "application/json", strings.NewReader(`{"pattern": "GET /none", "times": 0}`))
	require.NoError(t, err)
	resp.Body.Close()
	assert.Equal(t, 200, resp.StatusCode)
	assert.Empty(t, s.RequestFaults("").Keys())
	assert.Nil(t, s.RequestFaults("").Fired())

	status, err := postThing(s)
	require.NoError(t, err)
	assert.Equal(t, 503, status)
}

func TestSetRequestFaultValidates(t *testing.T) {
	s := testserver.New(t)
	assert.ErrorContains(t, s.RequestFaults("").Set(thingFault(0, testserver.FaultUnavailable)), "at least 1")
	assert.ErrorContains(t, s.RequestFaults("").Set(thingFault(1, "418")), `unknown kind "418"`)
	assert.ErrorContains(t, s.RequestFaults("").Set(testserver.RequestFault{Occurrence: 1, Kind: testserver.FaultUnavailable}), "must not be empty")
}

func TestRequestFaultTruncatedWithoutBodyResets(t *testing.T) {
	s := testserver.New(t)
	s.Handle("HEAD", "/api/2.0/things", func(req testserver.Request) any {
		return testserver.Response{StatusCode: 200}
	})
	require.NoError(t, s.RequestFaults("").Set(testserver.RequestFault{Request: "HEAD /api/2.0/things", Occurrence: 1, Kind: testserver.FaultTruncatedLate}))

	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	resp, err := client.Head(s.URL + "/api/2.0/things")
	if err == nil {
		resp.Body.Close()
	}
	require.Error(t, err)
}

func TestRequestFaultSkipsMarkedRequests(t *testing.T) {
	s, applied := newCountingServer(t)
	require.NoError(t, s.RequestFaults("").Set(thingFault(1, testserver.FaultUnavailable)))

	req, err := http.NewRequest(http.MethodPost, s.URL+"/api/2.0/things", strings.NewReader("{}"))
	require.NoError(t, err)
	req.Header.Set(testserver.NoFaultHeader, "1")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	resp.Body.Close()
	assert.Equal(t, 200, resp.StatusCode)
	assert.Equal(t, 1, *applied)
	assert.Empty(t, s.RequestFaults("").Keys())

	status, err := postThing(s)
	require.NoError(t, err)
	assert.Equal(t, 503, status)
}

func TestRequestFaultMatchesKeyAndOccurrence(t *testing.T) {
	s := testserver.New(t)
	s.Handle("GET", "/api/2.0/items/{id}", func(req testserver.Request) any {
		return map[string]string{}
	})
	// Name requests by their path with the id generalized, as acceptance tests do.
	s.RequestFaults("").SetKey(func(method, path string, query url.Values) string {
		return method + " " + strings.Replace(path, "/items/", "/items/[ID]-", 1)
	})
	require.NoError(t, s.RequestFaults("").Set(testserver.RequestFault{Request: "GET /api/2.0/items/*", Occurrence: 2, Kind: testserver.FaultUnavailable}))

	var statuses []int
	for _, id := range []string{"a", "b", "c"} {
		resp, err := http.Get(s.URL + "/api/2.0/items/" + id)
		require.NoError(t, err)
		resp.Body.Close()
		statuses = append(statuses, resp.StatusCode)
	}
	assert.Equal(t, []int{200, 503, 200}, statuses)
	assert.Equal(t, []string{"GET /api/2.0/items/[ID]-a", "GET /api/2.0/items/[ID]-b", "GET /api/2.0/items/[ID]-c"}, s.RequestFaults("").Keys())
	assert.Equal(t, "GET /api/2.0/items/[ID]-b", s.RequestFaults("").Fired().Key)
}

// getItemAs sends GET /api/2.0/items/x with token, if any, and returns the status.
func getItemAs(t *testing.T, s *testserver.Server, token string) int {
	req, err := http.NewRequest(http.MethodGet, s.URL+"/api/2.0/items/x", nil)
	require.NoError(t, err)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	resp.Body.Close()
	return resp.StatusCode
}

func TestRequestFaultsScopedByToken(t *testing.T) {
	s := testserver.New(t)
	s.Handle("GET", "/api/2.0/items/{id}", func(req testserver.Request) any {
		return map[string]string{}
	})
	// The user and service principal tokens of one test share its scope, as they share its workspace.
	userToken := testserver.UserNameTokenPrefix + "test1"
	spToken := testserver.ServicePrincipalTokenPrefix + "test1"
	otherToken := testserver.UserNameTokenPrefix + "test2"
	faults := s.RequestFaults(userToken)
	require.NoError(t, faults.Set(testserver.RequestFault{Request: "GET /api/2.0/items/x", Occurrence: 2, Kind: testserver.FaultUnavailable}))

	assert.Equal(t, 200, getItemAs(t, s, otherToken))
	assert.Equal(t, 200, getItemAs(t, s, ""))
	assert.Equal(t, 200, getItemAs(t, s, spToken))
	assert.Equal(t, 503, getItemAs(t, s, userToken))

	assert.Equal(t, []string{"GET /api/2.0/items/x", "GET /api/2.0/items/x"}, faults.Keys())
	assert.Empty(t, s.RequestFaults(otherToken).Keys())

	s.RemoveRequestFaults(userToken)
	assert.Equal(t, 200, getItemAs(t, s, userToken))
}

func TestRequestFaultKeyGetsQuery(t *testing.T) {
	s := testserver.New(t)
	s.Handle("GET", "/api/2.0/workspace/export", func(req testserver.Request) any {
		return map[string]string{}
	})
	s.RequestFaults("").SetKey(func(method, path string, query url.Values) string {
		return method + " " + path + "?path=" + query.Get("path")
	})
	require.NoError(t, s.RequestFaults("").Set(testserver.RequestFault{Request: "GET /api/2.0/workspace/export?path=/b", Occurrence: 1, Kind: testserver.FaultUnavailable}))

	var statuses []int
	for _, path := range []string{"/a", "/b", "/b"} {
		resp, err := http.Get(s.URL + "/api/2.0/workspace/export?path=" + url.QueryEscape(path))
		require.NoError(t, err)
		resp.Body.Close()
		statuses = append(statuses, resp.StatusCode)
	}
	assert.Equal(t, []int{200, 503, 200}, statuses)
	assert.Equal(t, "GET /api/2.0/workspace/export?path=/b", s.RequestFaults("").Fired().Key)
}

// failAfterFirst fails, after the handler ran, the request to path that comes after the first one
// the handler answered with ok.
type failAfterFirst struct {
	path     string
	answered bool
	seen     []string
}

func (f *failAfterFirst) FaultKind(r testserver.RecordedRequest) string {
	if r.Path == f.path && f.answered {
		return testserver.FaultBadGatewayLate
	}
	return ""
}

func (f *failAfterFirst) Responded(r testserver.RecordedRequest) {
	f.seen = append(f.seen, string(r.Response))
	if r.Path == f.path && r.Status == http.StatusOK {
		f.answered = true
	}
}

func TestRequestInterceptorDecidesFaults(t *testing.T) {
	s := testserver.New(t)
	calls := 0
	s.Handle("POST", "/api/2.0/items", func(req testserver.Request) any {
		calls++
		return map[string]string{"id": strings.Repeat("x", calls)}
	})
	faults := s.RequestFaults("")
	interceptor := &failAfterFirst{path: "/api/2.0/items"}
	faults.SetInterceptor(interceptor)

	var statuses []int
	for range 3 {
		req, err := http.NewRequest(http.MethodPost, s.URL+"/api/2.0/items", strings.NewReader(`{"name":"a"}`))
		require.NoError(t, err)
		req.Header.Set(httptransport.ResourceKeyHeader, "resources.jobs.foo")
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		resp.Body.Close()
		statuses = append(statuses, resp.StatusCode)
	}
	// The faults after the first request run the handler, so all three requests applied.
	assert.Equal(t, []int{200, 502, 502}, statuses)
	assert.Equal(t, 3, calls)
	assert.Equal(t, []string{`{"id":"x"}`, `{"id":"xx"}`, `{"id":"xxx"}`}, compactJSON(t, interceptor.seen))

	requests := faults.Requests()
	require.Len(t, requests, 3)
	assert.Equal(t, "POST /api/2.0/items", requests[1].Key)
	assert.JSONEq(t, `{"name":"a"}`, string(requests[1].Body))
	assert.Equal(t, "resources.jobs.foo", requests[1].Resource)
	assert.Equal(t, http.StatusOK, requests[1].Status)
	assert.JSONEq(t, `{"id":"xx"}`, string(requests[1].Response))

	faults.SetInterceptor(nil)
	resp, err := http.Post(s.URL+"/api/2.0/items", "application/json", strings.NewReader(`{}`))
	require.NoError(t, err)
	resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)
}

func TestRequestRecordingSkipsHandlerOnEarlyFault(t *testing.T) {
	s := testserver.New(t)
	s.Handle("GET", "/api/2.0/items/{id}", func(req testserver.Request) any {
		return map[string]string{}
	})
	faults := s.RequestFaults("")
	faults.SetRecording(true)
	require.NoError(t, faults.Set(testserver.RequestFault{Request: "GET /api/2.0/items/x", Occurrence: 1, Kind: testserver.FaultBadGateway}))

	assert.Equal(t, 502, getItemAs(t, s, ""))
	assert.Equal(t, 200, getItemAs(t, s, ""))
	requests := faults.Requests()
	require.Len(t, requests, 2)
	// The fault answered instead of the handler, so the first request has no response.
	assert.Equal(t, 0, requests[0].Status)
	assert.Nil(t, requests[0].Response)
	assert.Equal(t, http.StatusOK, requests[1].Status)
}

func compactJSON(t *testing.T, values []string) []string {
	var out []string
	for _, v := range values {
		var buf bytes.Buffer
		require.NoError(t, json.Compact(&buf, []byte(v)))
		out = append(out, buf.String())
	}
	return out
}
