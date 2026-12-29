package sdkgo

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/databricks-sdk-go"
	classicapierr "github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/config/credentials"
	"github.com/databricks/databricks-sdk-go/service/compute"
	classicfiles "github.com/databricks/databricks-sdk-go/service/files"
	"github.com/databricks/databricks-sdk-go/useragent"
	clusterpoliciesv2 "github.com/databricks/sdk-go/clusterpolicies/v2"
	"github.com/databricks/sdk-go/core/apierr"
	files "github.com/databricks/sdk-go/files/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	createPath       = "/api/2.0/dbfs/create"
	downloadPath     = "/api/2.0/fs/files" + downloadFile
	downloadFile     = "/Volumes/c/s/v/f"
	getPolicyPath    = "/api/2.0/policies/clusters/get"
	deletePolicyPath = "/api/2.0/policies/clusters/delete"
)

// recordedRequest is a request the test server received at one of the paths above.
type recordedRequest struct {
	header http.Header
	body   []byte
}

// testServer answers the n-th request at one of the paths above with the n-th of its
// handlers, and every later one with the last handler.
type testServer struct {
	*httptest.Server

	mu       sync.Mutex
	handlers []http.HandlerFunc
	requests []recordedRequest
}

func newTestServer(t *testing.T) *testServer {
	s := &testServer{}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(s.Close)
	return s
}

func (s *testServer) serve(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case createPath, downloadPath, getPolicyPath, deletePolicyPath:
	case "/.well-known/databricks-config":
		// Config resolution asks for the host's metadata, which these tests don't count.
		_, _ = w.Write([]byte(`{}`))
		return
	default:
		// Other requests, such as the probe of a port watcher (see
		// testserver.IsLocalhostProbe), can come before a test installs its handlers.
		http.NotFound(w, r)
		return
	}
	body, _ := io.ReadAll(r.Body)
	s.mu.Lock()
	s.requests = append(s.requests, recordedRequest{header: r.Header.Clone(), body: body})
	handler := s.handlers[min(len(s.requests), len(s.handlers))-1]
	s.mu.Unlock()
	handler(w, r)
}

// record runs call against handlers and returns the requests it made.
func (s *testServer) record(call func(), handlers ...http.HandlerFunc) []recordedRequest {
	s.mu.Lock()
	s.handlers = handlers
	s.requests = nil
	s.mu.Unlock()
	call()
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.requests
}

func respond(status int, header map[string]string, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		for k, v := range header {
			w.Header().Set(k, v)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}
}

var created = respond(http.StatusOK, nil, `{"handle": 7}`)

// resetConnection closes the connection with a TCP reset instead of a response.
func resetConnection(w http.ResponseWriter, r *http.Request) {
	conn, _, err := http.NewResponseController(w).Hijack()
	if err != nil {
		panic(err)
	}
	_ = conn.(*net.TCPConn).SetLinger(0)
	_ = conn.Close()
}

// clients returns a classic workspace client for the server and an sdk-go files client built
// with Options from the classic client's config.
func clients(t *testing.T, server *testServer, cfg *databricks.Config) (*databricks.WorkspaceClient, *files.Client) {
	cfg.Host = server.URL
	cfg.Token = "test-token"
	cfg.WorkspaceID = "1234"
	w, err := databricks.NewWorkspaceClient(cfg)
	require.NoError(t, err)
	opts, err := Options(w.Config)
	require.NoError(t, err)
	c, err := files.NewClient(t.Context(), opts...)
	require.NoError(t, err)
	return w, c
}

func createClassic(ctx context.Context, w *databricks.WorkspaceClient) error {
	_, err := w.Dbfs.Create(ctx, classicfiles.Create{Path: "/a", Overwrite: true})
	return err
}

func createModular(ctx context.Context, c *files.Client) error {
	path, overwrite := "/a", true
	_, err := c.Create(ctx, files.CreateRequest{Path: &path, Overwrite: &overwrite})
	return err
}

// getPolicyClassic returns the JSON of the policy that a classic get returns.
func getPolicyClassic(ctx context.Context, w *databricks.WorkspaceClient) (string, error) {
	policy, err := w.ClusterPolicies.Get(ctx, compute.GetClusterPolicyRequest{PolicyId: "a-policy"})
	if err != nil {
		return "", err
	}
	out, err := json.Marshal(policy)
	return string(out), err
}

// getPolicyModular returns the JSON of the policy that an sdk-go get returns.
func getPolicyModular(ctx context.Context, w *databricks.WorkspaceClient) (string, error) {
	c, err := NewClient(ctx, w.Config, clusterpoliciesv2.NewClient)
	if err != nil {
		return "", err
	}
	id := "a-policy"
	policy, err := c.GetPolicy(ctx, clusterpoliciesv2.GetPolicyRequest{PolicyId: &id})
	if err != nil {
		return "", err
	}
	out, err := json.Marshal(policy)
	return string(out), err
}

// deletePolicyClassic deletes a policy through the classic SDK, which reads no response.
func deletePolicyClassic(ctx context.Context, w *databricks.WorkspaceClient) (string, error) {
	return "", w.ClusterPolicies.Delete(ctx, compute.DeletePolicy{PolicyId: "a-policy"})
}

// deletePolicyModular deletes a policy through sdk-go, which reads no response.
func deletePolicyModular(ctx context.Context, w *databricks.WorkspaceClient) (string, error) {
	c, err := NewClient(ctx, w.Config, clusterpoliciesv2.NewClient)
	if err != nil {
		return "", err
	}
	id := "a-policy"
	_, err = c.DeletePolicy(ctx, clusterpoliciesv2.DeletePolicyRequest{PolicyId: &id})
	return "", err
}

// downloadContentsClassic returns the contents of downloadFile through the classic SDK.
func downloadContentsClassic(ctx context.Context, w *databricks.WorkspaceClient) (string, error) {
	resp, err := w.Files.Download(ctx, classicfiles.DownloadRequest{FilePath: downloadFile})
	if err != nil {
		return "", err
	}
	defer resp.Contents.Close()
	contents, err := io.ReadAll(resp.Contents)
	return string(contents), err
}

// downloadContentsModular returns the contents of downloadFile through sdk-go.
func downloadContentsModular(ctx context.Context, w *databricks.WorkspaceClient) (string, error) {
	c, err := NewClient(ctx, w.Config, files.NewClient)
	if err != nil {
		return "", err
	}
	path := downloadFile
	resp, err := c.DownloadFile(ctx, files.DownloadFileRequest{FilePath: &path})
	if err != nil {
		return "", err
	}
	defer resp.Contents.Close()
	contents, err := io.ReadAll(resp.Contents)
	return string(contents), err
}

// segmentsWithoutSDK returns the segments of userAgent other than those that name an SDK.
func segmentsWithoutSDK(userAgent string) []string {
	var segments []string
	for segment := range strings.FieldsSeq(userAgent) {
		if !strings.HasPrefix(segment, "databricks-sdk-go/") && !strings.HasPrefix(segment, "sdk-go-") {
			segments = append(segments, segment)
		}
	}
	return segments
}

func TestOptionsSendClassicHeaders(t *testing.T) {
	server := newTestServer(t)
	w, c := clients(t, server, &databricks.Config{})
	ctx := useragent.InContext(t.Context(), "cmd", "sdkgo-test")

	classic := server.record(func() { require.NoError(t, createClassic(ctx, w)) }, created)
	modular := server.record(func() { require.NoError(t, createModular(ctx, c)) }, created)
	require.Len(t, classic, 1)
	require.Len(t, modular, 1)
	classicHeader, modularHeader := classic[0].header, modular[0].header

	classicUA, modularUA := classicHeader.Get("User-Agent"), modularHeader.Get("User-Agent")
	assert.ElementsMatch(t, segmentsWithoutSDK(classicUA), segmentsWithoutSDK(modularUA))
	// The product comes first in both.
	assert.Equal(t, segmentsWithoutSDK(classicUA)[0], strings.Fields(classicUA)[0])
	assert.Equal(t, strings.Fields(classicUA)[0], strings.Fields(modularUA)[0])
	assert.Contains(t, segmentsWithoutSDK(modularUA), "cmd/sdkgo-test")
	assert.Contains(t, classicUA, classicSDKSegment)
	assert.NotContains(t, modularUA, "databricks-sdk-go/")
	assert.Contains(t, modularUA, "sdk-go-core/")
	assert.Contains(t, modularUA, "sdk-go-files/")

	// The traceparent is a random W3C trace context for each request.
	traceparent := `^00-[0-9a-f]{32}-[0-9a-f]{16}-[0-9a-f]{2}$`
	assert.Regexp(t, traceparent, classicHeader.Get("Traceparent"))
	assert.Regexp(t, traceparent, modularHeader.Get("Traceparent"))
	for _, h := range []http.Header{classicHeader, modularHeader} {
		h.Del("User-Agent")
		h.Del("Traceparent")
	}
	assert.Equal(t, classicHeader, modularHeader)
	assert.Equal(t, "Bearer test-token", modularHeader.Get("Authorization"))
	assert.Equal(t, "1234", modularHeader.Get("X-Databricks-Workspace-Id"))
	assert.JSONEq(t, string(classic[0].body), string(modular[0].body))
}

func TestOptionsRetryLikeClassic(t *testing.T) {
	tooManyRequests := respond(http.StatusTooManyRequests, map[string]string{"Retry-After": "1"},
		`{"error_code": "TOO_MANY_REQUESTS", "message": "slow down"}`)
	unavailable := respond(http.StatusServiceUnavailable, nil,
		`{"error_code": "TEMPORARILY_UNAVAILABLE", "message": "try again"}`)
	// slowUnavailable answers 503 after the end of a 1s retry window.
	slowUnavailable := func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(1200 * time.Millisecond):
			unavailable(w, r)
		case <-r.Context().Done():
		}
	}

	testCases := []struct {
		name string
		// retryTimeoutSeconds is the classic retry window.
		retryTimeoutSeconds int
		handlers            []http.HandlerFunc
		// resetsConnection reports whether handlers reset the connection.
		resetsConnection bool
		wantAttempts     int
		wantStatus       int
	}{
		{
			name:         "429 with Retry-After",
			handlers:     []http.HandlerFunc{tooManyRequests, created},
			wantAttempts: 2,
		},
		{
			name:         "503",
			handlers:     []http.HandlerFunc{unavailable, created},
			wantAttempts: 2,
		},
		{
			name:             "connection reset",
			handlers:         []http.HandlerFunc{resetConnection, created},
			resetsConnection: true,
			wantAttempts:     2,
		},
		{
			// The classic retrier (databricks-sdk-go retries.Run) waits in a select on the
			// retry window's context and its backoff timer. The window doesn't cancel a
			// request in flight, so a 503 that arrives after the window ends means the
			// window has already expired when the retrier starts its backoff (at least 1s).
			// With a 503 inside the window, the first backoff (1s plus 50-750ms of jitter)
			// could end as little as 50ms after it, and when the runtime woke up late, past
			// both (seen on Windows CI), the timer could win and the client retried once more.
			name:                "503 past the retry window",
			retryTimeoutSeconds: 1,
			handlers:            []http.HandlerFunc{slowUnavailable},
			wantAttempts:        1,
			wantStatus:          http.StatusServiceUnavailable,
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			server := newTestServer(t)
			w, c := clients(t, server, &databricks.Config{RetryTimeoutSeconds: tc.retryTimeoutSeconds})

			var classicErr, modularErr error
			classic := server.record(func() { classicErr = createClassic(t.Context(), w) }, tc.handlers...)
			modular := server.record(func() { modularErr = createModular(t.Context(), c) }, tc.handlers...)

			assert.Len(t, modular, len(classic))
			// Go on Windows reports a reset as "forcibly closed", which the classic client
			// doesn't retry.
			if !tc.resetsConnection || runtime.GOOS != "windows" {
				assert.Len(t, classic, tc.wantAttempts)
			}
			assert.Equal(t, classicErr == nil, modularErr == nil)
			if tc.wantStatus == 0 {
				return
			}
			classicAPIErr, ok := errors.AsType[*classicapierr.APIError](classicErr)
			require.True(t, ok, "classic error: %v", classicErr)
			modularAPIErr, ok := errors.AsType[*apierr.APIError](modularErr)
			require.True(t, ok, "modular error: %v", modularErr)
			assert.Equal(t, tc.wantStatus, classicAPIErr.StatusCode)
			assert.Equal(t, tc.wantStatus, modularAPIErr.HTTPStatusCode())
			assert.Equal(t, classicAPIErr.Message, modularAPIErr.Message())
		})
	}
}

// captureLogs returns a context whose debug logs go to the returned buffer, without times.
func captureLogs(ctx context.Context) (context.Context, *bytes.Buffer) {
	var buf bytes.Buffer
	handler := slog.NewTextHandler(&buf, &slog.HandlerOptions{
		Level: log.LevelDebug,
		ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
			if a.Key == slog.TimeKey {
				return slog.Attr{}
			}
			return a
		},
	})
	return log.NewContext(ctx, slog.New(handler)), &buf
}

func TestOptionsLogLikeClassic(t *testing.T) {
	server := newTestServer(t)
	w, c := clients(t, server, &databricks.Config{})
	withToken := respond(http.StatusOK, nil, `{"handle": 7, "token": "dapi-secret-value"}`)

	classicCtx, classicLogs := captureLogs(t.Context())
	server.record(func() { require.NoError(t, createClassic(classicCtx, w)) }, withToken)
	modularCtx, modularLogs := captureLogs(t.Context())
	server.record(func() { require.NoError(t, createModular(modularCtx, c)) }, withToken)

	assert.Equal(t, classicLogs.String(), modularLogs.String())
	assert.Equal(t, 1, strings.Count(modularLogs.String(), "POST "+createPath))
	assert.Contains(t, modularLogs.String(), "**REDACTED**")
	assert.NotContains(t, modularLogs.String(), "dapi-secret-value")
}

func TestOptionsTimeOutLikeClassic(t *testing.T) {
	server := newTestServer(t)
	w, c := clients(t, server, &databricks.Config{HTTPTimeoutSeconds: 1})
	stall := func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }

	var classicErr, modularErr error
	classic := server.record(func() { classicErr = createClassic(t.Context(), w) }, stall)
	modular := server.record(func() { modularErr = createModular(t.Context(), c) }, stall)

	assert.Len(t, classic, 1)
	assert.Len(t, modular, 1)
	require.ErrorContains(t, classicErr, "request timed out after 1s of inactivity")
	require.Error(t, modularErr)
	assert.Equal(t, classicErr.Error(), modularErr.Error())
}

func TestOptionsSendOtherHostsUnchanged(t *testing.T) {
	server := newTestServer(t)
	w, _ := clients(t, server, &databricks.Config{})
	httpClient, err := newHTTPClient(w.Config)
	require.NoError(t, err)

	var header http.Header
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header = r.Header.Clone()
	}))
	t.Cleanup(other.Close)

	resp, err := httpClient.Get(other.URL + "/presigned")
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Empty(t, header.Get("Authorization"))
	assert.Empty(t, header.Get("Traceparent"))
}

func TestOptionsSendBodyOfGet(t *testing.T) {
	server := newTestServer(t)
	w, _ := clients(t, server, &databricks.Config{})
	httpClient, err := newHTTPClient(w.Config)
	require.NoError(t, err)

	requests := server.record(func() {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, server.URL+createPath, strings.NewReader(`{"path": "/a"}`))
		require.NoError(t, err)
		resp, err := httpClient.Do(req)
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
	}, created)

	require.Len(t, requests, 1)
	assert.JSONEq(t, `{"path": "/a"}`, string(requests[0].body))
	assert.Equal(t, "Bearer test-token", requests[0].header.Get("Authorization"))
}

// callResult is what a call returns: its value, or the text of its error with the header
// values of the request log that change with each run masked.
type callResult struct {
	value string
	err   string
}

// runSpecificHeader matches a header line of a request log whose value changes with each run.
var runSpecificHeader = regexp.MustCompile(`(?m)^([<>] \* (?:Date|Traceparent|User-Agent): ).*$`)

// resultOf returns the callResult of a call.
func resultOf(value string, err error) callResult {
	if err != nil {
		return callResult{err: runSpecificHeader.ReplaceAllString(err.Error(), "${1}(varies)")}
	}
	return callResult{value: value}
}

// modularResult returns the callResult of call, a call through sdk-go, on the context that
// NewCommand gives a modular command, whose error it formats as root.Execute does.
func modularResult(
	t *testing.T,
	w *databricks.WorkspaceClient,
	call func(context.Context, *databricks.WorkspaceClient) (string, error),
) callResult {
	ctx := withDecodeErrorSlot(t.Context())
	value, err := call(ctx, w)
	if err != nil {
		err = describeLikeExecute(ctx, classicDecodeError(ctx, err))
	}
	return resultOf(value, err)
}

func TestOptionsReturnResponseBodyLikeClassic(t *testing.T) {
	testCases := []struct {
		name    string
		handler http.HandlerFunc
		classic func(context.Context, *databricks.WorkspaceClient) (string, error)
		modular func(context.Context, *databricks.WorkspaceClient) (string, error)
		// wantAccept is the Accept header of the request. The classic client reads a response
		// in full when the request asks for JSON, and streams a response that isn't JSON to a
		// request that doesn't.
		wantAccept string
		want       callResult
	}{
		{
			name:       "JSON body",
			handler:    respond(http.StatusOK, nil, `{"policy_id": "a-policy"}`),
			classic:    getPolicyClassic,
			modular:    getPolicyModular,
			wantAccept: "application/json",
			want:       callResult{value: `{"policy_id":"a-policy"}`},
		},
		{
			name:       "body that isn't valid JSON",
			handler:    respond(http.StatusOK, nil, `{"policy_id": oops}`),
			classic:    getPolicyClassic,
			modular:    getPolicyModular,
			wantAccept: "application/json",
			want: callResult{err: "failed to unmarshal response body: invalid character 'o' looking for beginning of value. " +
				"This is likely a bug in the Databricks SDK for Go or the underlying REST API. Please report this issue " +
				"with the following debugging information to the SDK issue tracker at " +
				"https://github.com/databricks/databricks-sdk-go/issues. Request log:\n" +
				"```\n" +
				"GET /api/2.0/policies/clusters/get?policy_id=a-policy\n" +
				"> * Host: \n" +
				"> * Accept: application/json\n" +
				"> * Authorization: REDACTED\n" +
				"> * Traceparent: (varies)\n" +
				"> * User-Agent: (varies)\n" +
				"> * X-Databricks-Workspace-Id: 1234\n" +
				"< HTTP/1.1 200 OK\n" +
				"< * Content-Length: 19\n" +
				"< * Content-Type: application/json\n" +
				"< * Date: (varies)\n" +
				"< {\"policy_id\": oops}\n" +
				"```"},
		},
		{
			name:       "body that isn't valid JSON, which the call doesn't read",
			handler:    respond(http.StatusOK, nil, "oops"),
			classic:    deletePolicyClassic,
			modular:    deletePolicyModular,
			wantAccept: "application/json",
		},
		{
			name:       "empty body",
			handler:    respond(http.StatusOK, nil, ""),
			classic:    getPolicyClassic,
			modular:    getPolicyModular,
			wantAccept: "application/json",
			want:       callResult{value: `{}`},
		},
		{
			name: "HTML body",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/html")
				_, _ = w.Write([]byte("<html><body>Sign in</body></html>"))
			},
			classic:    getPolicyClassic,
			modular:    getPolicyModular,
			wantAccept: "application/json",
			want:       callResult{err: "received HTML response instead of JSON"},
		},
		{
			name:       "HTML body sent as JSON",
			handler:    respond(http.StatusOK, nil, "<html><body>Sign in</body></html>"),
			classic:    getPolicyClassic,
			modular:    getPolicyModular,
			wantAccept: "application/json",
			want:       callResult{err: "received HTML response instead of JSON"},
		},
		{
			name: "streamed body",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/octet-stream")
				_, _ = w.Write([]byte("file contents"))
			},
			classic:    downloadContentsClassic,
			modular:    downloadContentsModular,
			wantAccept: "application/octet-stream",
			want:       callResult{value: "file contents"},
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			server := newTestServer(t)
			w, _ := clients(t, server, &databricks.Config{})

			var classic, modular callResult
			server.record(func() { classic = resultOf(tc.classic(t.Context(), w)) }, tc.handler)
			requests := server.record(func() { modular = modularResult(t, w, tc.modular) }, tc.handler)

			require.Len(t, requests, 1)
			assert.Equal(t, tc.wantAccept, requests[0].header.Get("Accept"))
			assert.Equal(t, tc.want, classic)
			assert.Equal(t, tc.want, modular)
		})
	}
}

// secondaryTokenCredentials authenticates a request with a token and the secondary token
// header of Azure service principal auth.
type secondaryTokenCredentials struct{}

func (secondaryTokenCredentials) Name() string { return "secondary-token" }

func (secondaryTokenCredentials) Configure(context.Context, *config.Config) (credentials.CredentialsProvider, error) {
	return credentials.CredentialsProviderFn(func(r *http.Request) error {
		r.Header.Set("Authorization", "Bearer test-token")
		r.Header.Set("X-Databricks-Azure-SP-Management-Token", "management-secret")
		return nil
	}), nil
}

func TestOptionsReturnDecodeErrorWithSecondaryTokenLikeClassic(t *testing.T) {
	server := newTestServer(t)
	w, _ := clients(t, server, &databricks.Config{Credentials: secondaryTokenCredentials{}})
	invalid := respond(http.StatusOK, nil, `{"policy_id": oops}`)

	var classic, modular callResult
	server.record(func() { classic = resultOf(getPolicyClassic(t.Context(), w)) }, invalid)
	server.record(func() { modular = modularResult(t, w, getPolicyModular) }, invalid)

	// The request log of the classic error holds this header, as the classic client builds it.
	require.Contains(t, classic.err, "> * X-Databricks-Azure-Sp-Management-Token: ")
	assert.Equal(t, classic, modular)
}

// visitorFailureCredentials authenticates a request with a token, and fails each attempt at
// getPolicyPath from the failFrom-th on with an error that wraps a JSON syntax error, as a
// token source that can't parse its token does.
type visitorFailureCredentials struct {
	failFrom int32
	attempts *atomic.Int32
}

func (visitorFailureCredentials) Name() string { return "visitor-failure" }

func (c visitorFailureCredentials) Configure(context.Context, *config.Config) (credentials.CredentialsProvider, error) {
	return credentials.CredentialsProviderFn(func(r *http.Request) error {
		if r.URL.Path != getPolicyPath || c.attempts.Add(1) < c.failFrom {
			r.Header.Set("Authorization", "Bearer test-token")
			return nil
		}
		var token any
		return fmt.Errorf("parse token: %w", json.Unmarshal([]byte("oops"), &token))
	}), nil
}

func TestOptionsReturnVisitorErrorLikeClassic(t *testing.T) {
	policy := respond(http.StatusOK, nil, `{"policy_id": "a-policy"}`)
	unavailable := respond(http.StatusServiceUnavailable, nil,
		`{"error_code": "TEMPORARILY_UNAVAILABLE", "message": "try again"}`)
	testCases := []struct {
		name     string
		failFrom int32
		handlers []http.HandlerFunc
	}{
		{
			name:     "first attempt",
			failFrom: 1,
			handlers: []http.HandlerFunc{policy},
		},
		{
			name:     "attempt after a retried 503",
			failFrom: 2,
			handlers: []http.HandlerFunc{unavailable, policy},
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			server := newTestServer(t)
			attempts := &atomic.Int32{}
			w, _ := clients(t, server, &databricks.Config{
				Credentials: visitorFailureCredentials{failFrom: tc.failFrom, attempts: attempts},
			})

			var classic, modular callResult
			classicRequests := server.record(func() { classic = resultOf(getPolicyClassic(t.Context(), w)) }, tc.handlers...)
			attempts.Store(0)
			modularRequests := server.record(func() { modular = modularResult(t, w, getPolicyModular) }, tc.handlers...)

			assert.Contains(t, classic.err, "parse token: invalid character 'o' looking for beginning of value")
			assert.Len(t, classicRequests, int(tc.failFrom-1))
			assert.Len(t, modularRequests, int(tc.failFrom-1))
			assert.Equal(t, classic, modular)
		})
	}
}

func TestClassicDecodeErrorOnlyForItsBody(t *testing.T) {
	testCases := []struct {
		name string
		// otherHost reports whether a request to another host goes out after the delete.
		otherHost bool
		// sdkGoBody is the body whose decode fails in the error of sdk-go.
		sdkGoBody   string
		wantClassic bool
	}{
		{
			name:        "the same body",
			sdkGoBody:   "oops",
			wantClassic: true,
		},
		{
			name:      "another body",
			sdkGoBody: `{"policy_id": oops}`,
		},
		{
			name:      "the same body after a request to another host",
			otherHost: true,
			sdkGoBody: "oops",
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			server := newTestServer(t)
			w, _ := clients(t, server, &databricks.Config{})
			ctx := withDecodeErrorSlot(t.Context())

			// sdk-go doesn't read the body of a delete, so the classic error stays in the slot.
			server.record(func() {
				_, err := deletePolicyModular(ctx, w)
				require.NoError(t, err)
			}, respond(http.StatusOK, nil, "oops"))
			if tc.otherHost {
				other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
				t.Cleanup(other.Close)
				httpClient, err := newHTTPClient(w.Config)
				require.NoError(t, err)
				req, err := http.NewRequestWithContext(ctx, http.MethodGet, other.URL, nil)
				require.NoError(t, err)
				resp, err := httpClient.Do(req)
				require.NoError(t, err)
				require.NoError(t, resp.Body.Close())
			}

			var v any
			sdkGoErr := fmt.Errorf("failed to unmarshal response body: %w", json.Unmarshal([]byte(tc.sdkGoBody), &v))
			got := classicDecodeError(ctx, sdkGoErr)

			if tc.wantClassic {
				assert.Contains(t, got.Error(), "invalid character 'o' looking for beginning of value. This is likely a bug")
				assert.Contains(t, got.Error(), "\nPOST /api/2.0/policies/clusters/delete\n")
			} else {
				assert.Equal(t, sdkGoErr, got)
			}
		})
	}
}

// reportOf returns the bug-report prompt and request log that follow the JSON error in
// the text of a decode error.
func reportOf(err string) string {
	_, report, _ := strings.Cut(err, ". This is likely a bug")
	return report
}

// createModularFrom creates a file through sdk-go with a client built from w's config, as
// a command builds its client.
func createModularFrom(ctx context.Context, w *databricks.WorkspaceClient) (string, error) {
	c, err := NewClient(ctx, w.Config, files.NewClient)
	if err != nil {
		return "", err
	}
	return "", createModular(ctx, c)
}

func TestClassicDecodeErrorReportsAWrongTypeLikeClassic(t *testing.T) {
	testCases := []struct {
		name    string
		handler http.HandlerFunc
		classic func(context.Context, *databricks.WorkspaceClient) (string, error)
		modular func(context.Context, *databricks.WorkspaceClient) (string, error)
		// wantLog is a part of the request log that both reports hold.
		wantLog string
	}{
		{
			name:    "GET",
			handler: respond(http.StatusOK, nil, `[1]`),
			classic: getPolicyClassic,
			modular: getPolicyModular,
			wantLog: "```\nGET /api/2.0/policies/clusters/get?policy_id=a-policy\n> * Host: \n",
		},
		{
			name:    "POST with a JSON body",
			handler: respond(http.StatusOK, nil, `{"handle": true}`),
			classic: func(ctx context.Context, w *databricks.WorkspaceClient) (string, error) {
				return "", createClassic(ctx, w)
			},
			modular: createModularFrom,
			wantLog: "\n> {\n>   \"overwrite\": true,\n>   \"path\": \"/a\"\n> }\n< HTTP/1.1 200 OK\n",
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			server := newTestServer(t)
			w, _ := clients(t, server, &databricks.Config{})

			var classic, modular callResult
			var modularErr error
			server.record(func() { classic = resultOf(tc.classic(t.Context(), w)) }, tc.handler)
			server.record(func() {
				ctx := withDecodeErrorSlot(t.Context())
				_, err := tc.modular(ctx, w)
				modularErr = classicDecodeError(ctx, err)
				modular = resultOf("", modularErr)
			}, tc.handler)

			assert.Contains(t, classic.err, tc.wantLog)
			assert.True(t, strings.HasPrefix(modular.err, "failed to unmarshal response body: json: cannot unmarshal "), modular.err)
			assert.NotEmpty(t, reportOf(classic.err))
			assert.Equal(t, reportOf(classic.err), reportOf(modular.err))
			_, ok := errors.AsType[*json.UnmarshalTypeError](modularErr)
			assert.True(t, ok)
		})
	}
}

func TestClassicDecodeErrorReportsTheLatestCall(t *testing.T) {
	server := newTestServer(t)
	w, _ := clients(t, server, &databricks.Config{})
	ctx := withDecodeErrorSlot(t.Context())

	var err error
	server.record(func() {
		_, err = getPolicyModular(ctx, w)
		require.NoError(t, err)
		_, err = getPolicyModular(ctx, w)
	}, respond(http.StatusOK, nil, `{"policy_id": "first"}`), respond(http.StatusOK, nil, `[2]`))

	require.Error(t, err)
	got := classicDecodeError(ctx, err).Error()
	assert.Contains(t, got, "< [\n<   2\n< ]\n```")
	assert.NotContains(t, got, "first")
}

func TestClassicDecodeErrorKeepsOtherErrors(t *testing.T) {
	var v bool
	sdkGoErr := fmt.Errorf("failed to unmarshal response body: %w", json.Unmarshal([]byte("1"), &v))
	testCases := []struct {
		name string
		err  error
		// noSlot reports whether the context has no slot, as that of a legacy command.
		noSlot bool
		// then is the call that follows a get of a policy, which leaves nothing in the slot.
		then func(t *testing.T, ctx context.Context, w *databricks.WorkspaceClient)
	}{
		{
			name: "no error",
		},
		{
			name: "an error that isn't a decode error",
			err:  errors.New("boom"),
		},
		{
			name: "a wrapper of sdk-go's decode error",
			err:  fmt.Errorf("get: %w", sdkGoErr),
		},
		{
			name:   "a decode error on a context without a slot",
			err:    sdkGoErr,
			noSlot: true,
		},
		{
			name: "a decode error after a streamed response",
			err:  sdkGoErr,
			then: func(t *testing.T, ctx context.Context, w *databricks.WorkspaceClient) {
				_, err := downloadContentsModular(ctx, w)
				require.NoError(t, err)
			},
		},
		{
			name: "a decode error after a request to another host",
			err:  sdkGoErr,
			then: func(t *testing.T, ctx context.Context, w *databricks.WorkspaceClient) {
				other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
				t.Cleanup(other.Close)
				httpClient, err := newHTTPClient(w.Config)
				require.NoError(t, err)
				req, err := http.NewRequestWithContext(ctx, http.MethodGet, other.URL, nil)
				require.NoError(t, err)
				resp, err := httpClient.Do(req)
				require.NoError(t, err)
				require.NoError(t, resp.Body.Close())
			},
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			server := newTestServer(t)
			w, _ := clients(t, server, &databricks.Config{})
			ctx := t.Context()
			if !tc.noSlot {
				ctx = withDecodeErrorSlot(ctx)
			}

			server.record(func() {
				_, err := getPolicyModular(ctx, w)
				require.NoError(t, err)
				if tc.then != nil {
					tc.then(t, ctx, w)
				}
			}, respond(http.StatusOK, nil, `{"policy_id": "a-policy"}`), func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/octet-stream")
				_, _ = w.Write([]byte("file contents"))
			})

			assert.Equal(t, tc.err, classicDecodeError(ctx, tc.err))
		})
	}
}

// deadlineTransport records whether the context of each request at createPath has a deadline.
type deadlineTransport struct {
	mu        sync.Mutex
	deadlines []bool
}

func (t *deadlineTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Path == createPath {
		_, ok := req.Context().Deadline()
		t.mu.Lock()
		t.deadlines = append(t.deadlines, ok)
		t.mu.Unlock()
	}
	return http.DefaultTransport.RoundTrip(req)
}

func TestOptionsSetNoCallDeadline(t *testing.T) {
	server := newTestServer(t)
	recorder := &deadlineTransport{}
	w, c := clients(t, server, &databricks.Config{HTTPTransport: recorder})

	server.record(func() { require.NoError(t, createClassic(t.Context(), w)) }, created)
	server.record(func() { require.NoError(t, createModular(t.Context(), c)) }, created)

	// The classic client bounds attempts and the retry window but not a call, and sdk-go's
	// 5-minute call deadline would show here.
	assert.Equal(t, []bool{false, false}, recorder.deadlines)
}

func TestOptionsTimeOutOtherHosts(t *testing.T) {
	server := newTestServer(t)
	w, _ := clients(t, server, &databricks.Config{HTTPTimeoutSeconds: 1})
	httpClient, err := newHTTPClient(w.Config)
	require.NoError(t, err)

	// The other host accepts the request and never answers it.
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	t.Cleanup(other.Close)

	resp, err := httpClient.Get(other.URL + "/presigned")
	if resp != nil {
		_ = resp.Body.Close()
	}
	require.ErrorContains(t, err, "timeout awaiting response headers")
}

func TestOptionsTimeOutOtherHostsBeneathWrapper(t *testing.T) {
	server := newTestServer(t)
	w, _ := clients(t, server, &databricks.Config{HTTPTimeoutSeconds: 1, HTTPTransport: httptransport.RetriedDelete(nil, func() bool { return false })})
	httpClient, err := newHTTPClient(w.Config)
	require.NoError(t, err)

	// The other host accepts the request and never answers it.
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	t.Cleanup(other.Close)

	// Bounds the test if the header timeout is missing.
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, other.URL+"/presigned", nil)
	require.NoError(t, err)
	resp, err := httpClient.Do(req)
	if resp != nil {
		_ = resp.Body.Close()
	}
	require.ErrorContains(t, err, "timeout awaiting response headers")
}

func TestOptionsSendJSONBodyWithSortedKeys(t *testing.T) {
	server := newTestServer(t)
	w, c := clients(t, server, &databricks.Config{})
	httpClient, err := newHTTPClient(w.Config)
	require.NoError(t, err)

	requests := server.record(func() {
		body := `{"path":"/a","overwrite":true,"handle":18000000000000000123,` +
			`"meta":{"z":1.5,"a":"<b>"}}`
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost,
			server.URL+createPath, strings.NewReader(body))
		require.NoError(t, err)
		req.Header.Set("Content-Type", "application/json")
		resp, err := httpClient.Do(req)
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
	}, created)
	require.Len(t, requests, 1)
	want := `{"handle":18000000000000000123,"meta":{"a":"\u003cb\u003e","z":1.5},` +
		`"overwrite":true,"path":"/a"}`
	assert.Equal(t, want, string(requests[0].body))

	classic := server.record(func() {
		require.NoError(t, createClassic(t.Context(), w))
	}, created)
	modular := server.record(func() {
		require.NoError(t, createModular(t.Context(), c))
	}, created)
	require.Len(t, classic, 1)
	require.Len(t, modular, 1)
	assert.Equal(t, string(classic[0].body), string(modular[0].body))
}
