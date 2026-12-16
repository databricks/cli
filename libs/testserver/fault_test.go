package testserver_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/databricks/cli/libs/testserver"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFaultRulesNoMatch(t *testing.T) {
	fr := testserver.NewFaultRules()
	fr.Set("tok", "GET /foo", 504, "body", 0, 1, "")

	assert.Nil(t, fr.Check("POST", "/foo", "tok", nil))
	assert.Nil(t, fr.Check("GET", "/bar", "tok", nil))
	assert.Nil(t, fr.Check("GET", "/foo", "other", nil))
}

func TestFaultRulesExactMatch(t *testing.T) {
	fr := testserver.NewFaultRules()
	fr.Set("tok", "PUT /api/2.0/jobs/123", 504, "body", 0, 1, "")

	rule := fr.Check("PUT", "/api/2.0/jobs/123", "tok", nil)
	require.NotNil(t, rule)
	assert.Equal(t, 504, rule.StatusCode)
	assert.Equal(t, "body", rule.Body)
}

func TestFaultRulesWildcardMatch(t *testing.T) {
	fr := testserver.NewFaultRules()
	fr.Set("tok", "PUT /api/2.0/permissions/pipelines/*", 504, "body", 0, 2, "")

	assert.NotNil(t, fr.Check("PUT", "/api/2.0/permissions/pipelines/abc", "tok", nil))
	assert.NotNil(t, fr.Check("PUT", "/api/2.0/permissions/pipelines/xyz", "tok", nil))
	assert.Nil(t, fr.Check("PUT", "/api/2.0/permissions/pipelines/xyz", "tok", nil)) // exhausted
}

func TestFaultRulesWildcardPatterns(t *testing.T) {
	for _, tc := range []struct {
		name    string
		pattern string
		path    string
		match   bool
	}{
		{"middle", "POST /versions/*/complete", "/versions/42/complete", true},
		{"middle_empty", "POST /versions/*/complete", "/versions//complete", true},
		{"middle_does_not_span_slashes", "POST /versions/*/complete", "/versions/42/other/complete", false},
		{"wrong_endpoint", "POST /versions/*/complete", "/versions/42/heartbeat", false},
		{"extra_prefix", "POST /versions/*/complete", "/other/versions/42/complete", false},
		{"extra_suffix", "POST /versions/*/complete", "/versions/42/complete/extra", false},
		{"multiple", "POST /deployments/*/versions/*/complete", "/deployments/123/versions/42/complete", true},
		{"trailing", "POST /versions/*", "/versions/42", true},
		{"trailing_does_not_span_slashes", "POST /versions/*", "/versions/42/operations/1", false},
		{"trailing_empty", "POST /versions/*", "/versions/", true},
		{"recursive_trailing", "POST /versions/**", "/versions/42/operations/1", true},
		{"recursive_empty", "POST /versions/**", "/versions/", true},
		{"recursive_middle", "POST /**/complete", "/deployments/123/versions/42/complete", true},
		{"recursive_wrong_suffix", "POST /**/complete", "/deployments/123/versions/42/heartbeat", false},
		{"literal_metacharacters", "POST /v1.0/[id]?", "/v1.0/[id]?", true},
		{"metacharacters_do_not_match", "POST /v1.0/[id]?", "/v1x0/i", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fr := testserver.NewFaultRules()
			fr.Set("tok", tc.pattern, 500, "body", 0, 1, "")
			assert.Equal(t, tc.match, fr.Check("POST", tc.path, "tok", nil) != nil)
		})
	}
}

func TestFaultRulesOffset(t *testing.T) {
	fr := testserver.NewFaultRules()
	fr.Set("tok", "GET /foo", 504, "body", 2, 1, "")

	assert.Nil(t, fr.Check("GET", "/foo", "tok", nil))    // offset 2→1
	assert.Nil(t, fr.Check("GET", "/foo", "tok", nil))    // offset 1→0
	assert.NotNil(t, fr.Check("GET", "/foo", "tok", nil)) // fires
	assert.Nil(t, fr.Check("GET", "/foo", "tok", nil))    // exhausted
}

func TestFaultRulesTimes(t *testing.T) {
	fr := testserver.NewFaultRules()
	fr.Set("tok", "GET /foo", 504, "body", 0, 3, "")

	for range 3 {
		assert.NotNil(t, fr.Check("GET", "/foo", "tok", nil))
	}
	assert.Nil(t, fr.Check("GET", "/foo", "tok", nil)) // exhausted
}

func TestFaultRulesBodyContains(t *testing.T) {
	fr := testserver.NewFaultRules()
	fr.Set("tok", "POST /api/2.0/workspace/import", 403, "body", 0, 1, "state/resources.json")

	// Body without the substring must not match and must not consume the budget.
	assert.Nil(t, fr.Check("POST", "/api/2.0/workspace/import", "tok", []byte("path=state/deploy.lock")))
	// Body with the substring fires.
	assert.NotNil(t, fr.Check("POST", "/api/2.0/workspace/import", "tok", []byte("path=state/resources.json")))
	// Budget was only consumed by the matching request.
	assert.Nil(t, fr.Check("POST", "/api/2.0/workspace/import", "tok", []byte("path=state/resources.json")))
}

func TestServerFaultAfterHandlerKeepsTheHandlersEffect(t *testing.T) {
	var calls atomic.Int32
	server := testserver.New(t)
	server.Handle("POST", "/create", func(req testserver.Request) any {
		calls.Add(1)
		return map[string]string{"status": "created"}
	})

	body, err := json.Marshal(map[string]any{
		"pattern":       "POST /create",
		"status_code":   503,
		"body":          `{"error_code": "INJECTED", "message": "Fault injected by test."}`,
		"offset":        0,
		"times":         1,
		"after_handler": true,
	})
	require.NoError(t, err)

	setReq, err := http.NewRequest(http.MethodPost, server.URL+"/__testserver/fault", bytes.NewReader(body))
	require.NoError(t, err)
	setReq.Header.Set("Authorization", "Bearer dbapi-fault-test")
	setResp, err := http.DefaultClient.Do(setReq)
	require.NoError(t, err)
	require.Equal(t, 200, setResp.StatusCode)
	setResp.Body.Close()

	createReq, err := http.NewRequest(http.MethodPost, server.URL+"/create", bytes.NewReader([]byte("{}")))
	require.NoError(t, err)
	createReq.Header.Set("Authorization", "Bearer dbapi-fault-test")
	createResp, err := http.DefaultClient.Do(createReq)
	require.NoError(t, err)
	assert.Equal(t, 503, createResp.StatusCode)
	createResp.Body.Close()

	assert.Equal(t, int32(1), calls.Load())
}

func TestFaultRulesHandleRegistration(testingT *testing.T) {
	for _, afterHandler := range []bool{false, true} {
		testingT.Run(fmt.Sprintf("after_handler=%t", afterHandler), func(testingT *testing.T) {
			rules := testserver.NewFaultRules()
			body, err := json.Marshal(map[string]any{
				"pattern":       "PATCH /dashboards/*",
				"status_code":   http.StatusServiceUnavailable,
				"body":          `{"error_code":"INJECTED"}`,
				"offset":        1,
				"times":         1,
				"after_handler": afterHandler,
				"body_contains": "intended",
			})
			require.NoError(testingT, err)
			response := rules.HandleRegistration(testingT, testserver.Request{Token: "caller", Body: body})
			assert.Equal(testingT, http.StatusOK, response.StatusCode)
			assert.Empty(testingT, response.Body)
			assert.Nil(testingT, rules.Check(http.MethodPatch, "/dashboards/1", "other", []byte("intended")))
			assert.Nil(testingT, rules.Check(http.MethodPatch, "/dashboards/1", "caller", []byte("other")))
			assert.Nil(testingT, rules.Check(http.MethodPatch, "/dashboards/1", "caller", []byte("intended")))
			fault := rules.Check(http.MethodPatch, "/dashboards/1", "caller", []byte("intended"))
			require.NotNil(testingT, fault)
			assert.Equal(testingT, afterHandler, fault.AfterHandler)
			assert.Equal(testingT, http.StatusServiceUnavailable, fault.StatusCode)
			assert.Equal(testingT, `{"error_code":"INJECTED"}`, fault.Body)
			assert.Nil(testingT, rules.Check(http.MethodPatch, "/dashboards/1", "caller", []byte("intended")))
		})
	}
}

// setTruncateTestFault registers a fault rule on server for the test's token through /__testserver/fault and
// returns the endpoint's status.
func setTruncateTestFault(t *testing.T, server *testserver.Server, rule map[string]any) int {
	body, err := json.Marshal(rule)
	require.NoError(t, err)
	req, err := http.NewRequest(http.MethodPost, server.URL+"/__testserver/fault", bytes.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer dbapi-fault-test")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	resp.Body.Close()
	return resp.StatusCode
}

// getItem reads /item from server and returns its status and body, and the error reading the body.
func getItem(t *testing.T, server *testserver.Server) (int, []byte, error) {
	req, err := http.NewRequest(http.MethodGet, server.URL+"/item", nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer dbapi-fault-test")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	return resp.StatusCode, body, err
}

func TestServerFaultTruncateCutsTheHandlersBody(t *testing.T) {
	var calls atomic.Int32
	server := testserver.New(t)
	server.Handle("GET", "/item", func(req testserver.Request) any {
		calls.Add(1)
		return map[string]string{"name": "a long enough name"}
	})
	require.Equal(t, 200, setTruncateTestFault(t, server, map[string]any{
		"pattern":  "GET /item",
		"offset":   0,
		"times":    1,
		"truncate": true,
	}))

	status, body, err := getItem(t, server)
	assert.Equal(t, 200, status)
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
	assert.NotEmpty(t, body)
	assert.Equal(t, int32(1), calls.Load())

	// The rule fired once: the next read gets the whole body.
	_, body, err = getItem(t, server)
	require.NoError(t, err)
	assert.JSONEq(t, `{"name": "a long enough name"}`, string(body))
}

// recordingT records the errors the test server reports, so a test can check them without failing.
type recordingT struct {
	*testing.T
	errors []string
}

func (r *recordingT) Errorf(format string, args ...any) {
	r.errors = append(r.errors, fmt.Sprintf(format, args...))
}

func TestServerFaultTruncateFailsTheTestWithoutABody(t *testing.T) {
	for _, tc := range []struct {
		name   string
		method string
		status int
	}{
		{
			name:   "HEAD",
			method: http.MethodHead,
			status: http.StatusOK,
		},
		{
			name:   "204",
			method: http.MethodGet,
			status: http.StatusNoContent,
		},
		{
			name:   "304",
			method: http.MethodGet,
			status: http.StatusNotModified,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt := &recordingT{T: t}
			server := testserver.New(rt)
			server.Handle(tc.method, "/item", func(req testserver.Request) any {
				return testserver.Response{StatusCode: tc.status}
			})
			// A wildcard method matches HEAD too.
			require.Equal(t, 200, setTruncateTestFault(t, server, map[string]any{
				"pattern":  "* /item",
				"times":    1,
				"truncate": true,
			}))

			req, err := http.NewRequest(tc.method, server.URL+"/item", nil)
			require.NoError(t, err)
			req.Header.Set("Authorization", "Bearer dbapi-fault-test")
			resp, err := http.DefaultClient.Do(req)
			if err == nil {
				resp.Body.Close()
			}

			assert.Equal(t, []string{"truncate fault on " + tc.method + " /item: the response has no body to cut"}, rt.errors)
		})
	}
}

func TestFaultRulesHandleRegistrationRejectsUnsupportedOptions(testingT *testing.T) {
	for _, testCase := range []struct {
		name      string
		rule      map[string]any
		wantError string
	}{
		{
			name:      "truncate",
			rule:      map[string]any{"pattern": "GET /item", "times": 1, "truncate": true},
			wantError: "the proxy does not support truncate faults",
		},
		{
			name:      "other host",
			rule:      map[string]any{"pattern": "GET /item", "times": 1, "status_code": 503, "host": "storage"},
			wantError: "unknown host storage",
		},
	} {
		testingT.Run(testCase.name, func(testingT *testing.T) {
			rules := testserver.NewFaultRules()
			body, err := json.Marshal(testCase.rule)
			require.NoError(testingT, err)
			response := rules.HandleRegistration(testingT, testserver.Request{Token: "caller", Body: body})
			assert.Equal(testingT, http.StatusBadRequest, response.StatusCode)
			assert.JSONEq(testingT, fmt.Sprintf(`{"error":%q}`, testCase.wantError), string(response.Body))
			assert.Nil(testingT, rules.Check(http.MethodGet, "/item", "caller", nil))
		})
	}
}

func TestFaultRulesHandleRegistrationInvalidJSON(testingT *testing.T) {
	rules := testserver.NewFaultRules()
	response := rules.HandleRegistration(testingT, testserver.Request{Body: []byte("{")})
	assert.Equal(testingT, http.StatusBadRequest, response.StatusCode)
	assert.Equal(testingT, "application/json", response.Headers.Get("Content-Type"))
	assert.JSONEq(testingT, `{"error":"unexpected end of JSON input"}`, string(response.Body))
	assert.Nil(testingT, rules.Check(http.MethodGet, "/", "", nil))
}

func TestServerFaultTruncateCutsAnEmptyBody(t *testing.T) {
	// An empty 200 still promises a byte that never comes.
	rt := &recordingT{T: t}
	server := testserver.New(rt)
	server.Handle("GET", "/item", func(req testserver.Request) any {
		return testserver.Response{}
	})
	require.Equal(t, 200, setTruncateTestFault(t, server, map[string]any{
		"pattern":  "GET /item",
		"times":    1,
		"truncate": true,
	}))

	_, _, err := getItem(t, server)
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
	assert.Empty(t, rt.errors)
}
