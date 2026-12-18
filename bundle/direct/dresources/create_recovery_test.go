package dresources

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/common"
	sdktime "github.com/databricks/databricks-sdk-go/common/types/time"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/service/ml"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testFeatureName = "main.default.feat"

// featureCreateScript plays the given responses, in order, to the feature create and get
// requests. A response is an ml.Feature or a testserver.Response for an error.
type featureCreateScript struct {
	t       *testing.T
	creates []any
	gets    []any
	// onGet runs when a get request arrives, before its response is sent.
	onGet func()
	// transport, if set, is the client's HTTP transport.
	transport http.RoundTripper

	createCount int
	getCount    int
}

func (s *featureCreateScript) client() *databricks.WorkspaceClient {
	server := testserver.New(s.t)
	server.Handle("POST", "/api/2.0/feature-engineering/features", func(req testserver.Request) any {
		s.createCount++
		require.LessOrEqual(s.t, s.createCount, len(s.creates), "unexpected create request")
		return s.creates[s.createCount-1]
	})
	server.Handle("GET", "/api/2.0/feature-engineering/features/{full_name}", func(req testserver.Request) any {
		s.getCount++
		require.LessOrEqual(s.t, s.getCount, len(s.gets), "unexpected get request")
		if s.onGet != nil {
			s.onGet()
		}
		return s.gets[s.getCount-1]
	})
	testserver.AddDefaultHandlers(server)

	cfg := &databricks.Config{Host: server.URL, Token: "testtoken", HTTPTransport: s.transport}
	if s.transport != nil {
		// As the CLI's clients have it, so that the writes are tracked.
		httptransport.RetryReads((*config.Config)(cfg))
	}
	client, err := databricks.NewWorkspaceClient(cfg)
	require.NoError(s.t, err)
	return client
}

func featureError(status int, code, message string) testserver.Response {
	return testserver.Response{StatusCode: status, Body: map[string]string{"error_code": code, "message": message}}
}

var (
	// Real 504s from the feature-engineering gateway carry an empty message, which the SDK does
	// not retry.
	featureTimeout       = featureError(504, "DEADLINE_EXCEEDED", "")
	featureNotFound      = featureError(404, "NOT_FOUND", "Feature 'main.default.feat' not found.")
	featureAlreadyExists = featureError(409, "ALREADY_EXISTS", "Feature 'main.default.feat' already exists.")
	featureDenied        = featureError(403, "PERMISSION_DENIED", "denied")
	featureInvalid       = featureError(400, "INVALID_PARAMETER_VALUE", "invalid")
)

func requireStatus(t *testing.T, err error, status int) {
	t.Helper()
	apiErr, ok := errors.AsType[*apierr.APIError](err)
	require.True(t, ok, "not an API error: %v", err)
	assert.Equal(t, status, apiErr.StatusCode)
}

func testFeature(created time.Time) ml.Feature {
	return ml.Feature{FullName: testFeatureName, Description: "d", CreatedAt: sdktime.New(created)}
}

// createTestFeature runs DoCreate with fast retries.
func createTestFeature(t *testing.T, s *featureCreateScript, ctx context.Context) (string, *ml.Feature, error) {
	t.Helper()
	ctx = env.Set(ctx, retry.IntervalMsVariable, "1")
	r := (&ResourceFeature{}).New(s.client())
	return r.DoCreate(ctx, &ml.Feature{FullName: testFeatureName, Description: "d"})
}

func TestCreateRecoveryUsesResourceCreatedDespiteTimeout(t *testing.T) {
	s := &featureCreateScript{t: t, creates: []any{featureTimeout}, gets: []any{testFeature(time.Now())}}
	id, remote, err := createTestFeature(t, s, t.Context())
	require.NoError(t, err)
	assert.Equal(t, testFeatureName, id)
	assert.Equal(t, testFeatureName, remote.FullName)
	assert.Equal(t, 1, s.createCount)
}

func TestCreateRecoveryRejectsResourceThatPredatesRequest(t *testing.T) {
	s := &featureCreateScript{t: t, creates: []any{featureTimeout}, gets: []any{testFeature(time.Now().Add(-time.Hour))}}
	_, _, err := createTestFeature(t, s, t.Context())
	// The 504 has an empty message, so nothing follows the explanation; the bundle error output
	// appends the status code and details from the wrapped error.
	require.EqualError(t, err, "feature main.default.feat exists but was not created by this deployment")
	requireStatus(t, err, 504)
}

// featureTimeoutAt is featureTimeout from a server whose clock shows serverNow.
func featureTimeoutAt(serverNow time.Time) testserver.Response {
	resp := featureTimeout
	resp.Headers = http.Header{"Date": []string{serverNow.UTC().Format(http.TimeFormat)}}
	return resp
}

func TestCreateRecoveryRejectsResourceCreatedShortlyBeforeRequest(t *testing.T) {
	s := &featureCreateScript{t: t, creates: []any{featureTimeout}, gets: []any{testFeature(time.Now().Add(-30 * time.Second))}}
	_, _, err := createTestFeature(t, s, t.Context())
	require.EqualError(t, err, "feature main.default.feat exists but was not created by this deployment")
}

// The create time is compared with the server's clock, so a clock on this machine that runs behind
// does not let through a resource created that much before the request: here the server is 10
// minutes ahead, and the feature was created 5 minutes before the request.
func TestCreateRecoveryRejectsOlderResourceWhenClockRunsBehind(t *testing.T) {
	serverNow := time.Now().Add(10 * time.Minute)
	s := &featureCreateScript{t: t, creates: []any{featureTimeoutAt(serverNow)}, gets: []any{testFeature(serverNow.Add(-5 * time.Minute))}}
	_, _, err := createTestFeature(t, s, t.Context())
	require.EqualError(t, err, "feature main.default.feat exists but was not created by this deployment")
}

// A found resource has to pass the bound by this machine's clock too, so a Date header that is far
// in the past, e.g. from a proxy with a wrong clock, does not let through an older resource.
func TestCreateRecoveryRejectsOlderResourceWhenServerTimeIsInThePast(t *testing.T) {
	s := &featureCreateScript{t: t, creates: []any{featureTimeoutAt(time.Unix(0, 0))}, gets: []any{testFeature(time.Now().Add(-time.Hour))}}
	_, _, err := createTestFeature(t, s, t.Context())
	require.EqualError(t, err, "feature main.default.feat exists but was not created by this deployment")
}

// Without a usable Date header only the bound by this machine's clock applies.
func TestCreateRecoveryAllowsClockSkewWithoutServerTime(t *testing.T) {
	timeout := featureTimeout
	timeout.Headers = http.Header{"Date": []string{"unknown"}}
	s := &featureCreateScript{t: t, creates: []any{timeout}, gets: []any{testFeature(time.Now().Add(-30 * time.Second))}}
	_, _, err := createTestFeature(t, s, t.Context())
	require.NoError(t, err)
}

func TestEarliestCreateTime(t *testing.T) {
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	failedAt := func(serverNow time.Time) error {
		header := http.Header{"Date": []string{serverNow.Format(http.TimeFormat)}}
		return &apierr.APIError{StatusCode: 504, ResponseWrapper: &common.ResponseWrapper{Response: &http.Response{Header: header}}}
	}
	const elapsed = 75 * time.Second
	start := now.Add(-elapsed)

	// The clocks agree: the request was sent elapsed before the response.
	assert.Equal(t, start.Add(-serverCreateTimeSkew), earliestCreateTime(start, elapsed, failedAt(now)))
	// The response was stamped when the request arrived and delivered elapsed later: the bound by
	// the server's clock is earlier than the one by this machine's clock, which then applies.
	assert.Equal(t, start.Add(-createTimeSkew), earliestCreateTime(start, elapsed, failedAt(start)))
	// This machine's clock is 10 minutes behind the server's.
	assert.Equal(t, start.Add(10*time.Minute-serverCreateTimeSkew), earliestCreateTime(start, elapsed, failedAt(now.Add(10*time.Minute))))
	// No response.
	assert.Equal(t, start.Add(-createTimeSkew), earliestCreateTime(start, elapsed, errors.New("connection reset")))
}

func TestCreateRecoveryKeepsCreateErrorMessage(t *testing.T) {
	timeout := featureError(504, "DEADLINE_EXCEEDED", "The request timed out.")
	s := &featureCreateScript{t: t, creates: []any{timeout}, gets: []any{testFeature(time.Now().Add(-time.Hour))}}
	_, _, err := createTestFeature(t, s, t.Context())
	require.EqualError(t, err, "feature main.default.feat exists but was not created by this deployment: The request timed out.")
	requireStatus(t, err, 504)
}

func TestCreateRecoveryRejectsResourceWithoutCreateTime(t *testing.T) {
	s := &featureCreateScript{t: t, creates: []any{featureTimeout}, gets: []any{ml.Feature{FullName: testFeatureName}}}
	_, _, err := createTestFeature(t, s, t.Context())
	require.EqualError(t, err, "feature main.default.feat exists but has no create time, so it is not known to be created by this deployment")
	requireStatus(t, err, 504)
}

func TestCreateRecoveryRepeatsCreateWhileMissing(t *testing.T) {
	s := &featureCreateScript{
		t:       t,
		creates: []any{featureTimeout, testFeature(time.Now())},
		gets:    []any{featureNotFound},
	}
	id, _, err := createTestFeature(t, s, t.Context())
	require.NoError(t, err)
	assert.Equal(t, testFeatureName, id)
	assert.Equal(t, 2, s.createCount)
}

func TestCreateRecoveryLooksAgainAfterAlreadyExists(t *testing.T) {
	s := &featureCreateScript{
		t:       t,
		creates: []any{featureTimeout, featureAlreadyExists},
		gets:    []any{featureNotFound, testFeature(time.Now())},
	}
	id, _, err := createTestFeature(t, s, t.Context())
	require.NoError(t, err)
	assert.Equal(t, testFeatureName, id)
	assert.Equal(t, 2, s.createCount)
	assert.Equal(t, 2, s.getCount)
}

func TestCreateRecoveryGivesUpAfterMaxRetries(t *testing.T) {
	creates := []any{featureTimeout}
	var gets []any
	for range retry.MaxRetries {
		creates = append(creates, featureTimeout)
		gets = append(gets, featureNotFound)
	}
	gets = append(gets, featureNotFound)
	s := &featureCreateScript{t: t, creates: creates, gets: gets}
	_, _, err := createTestFeature(t, s, t.Context())
	requireStatus(t, err, 504)
	assert.Equal(t, 1+retry.MaxRetries, s.createCount)
	assert.Equal(t, 1+retry.MaxRetries, s.getCount)
}

func TestCreateRecoveryReturnsCreateErrorWhenReadFails(t *testing.T) {
	s := &featureCreateScript{t: t, creates: []any{featureTimeout}, gets: []any{featureDenied}}
	_, _, err := createTestFeature(t, s, t.Context())
	requireStatus(t, err, 504)
	assert.Equal(t, 1, s.createCount)
}

func TestCreateRecoveryReturnsNonTransientRepeatError(t *testing.T) {
	s := &featureCreateScript{
		t:       t,
		creates: []any{featureTimeout, featureInvalid},
		gets:    []any{featureNotFound},
	}
	_, _, err := createTestFeature(t, s, t.Context())
	require.ErrorContains(t, err, "invalid")
}

// resetFirstCreate sends the first create request to the server and then fails it as a connection
// reset while waiting for the response, as when the backend applied it and the response was lost.
// The SDK repeats a request that failed this way on its own.
type resetFirstCreate struct {
	resets int
}

func (r *resetFirstCreate) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil || req.Method != http.MethodPost || r.resets > 0 {
		return resp, err
	}
	r.resets++
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	return nil, &net.OpError{Op: "read", Net: "tcp", Err: errors.New("connection reset by peer")}
}

func TestCreateRecoveryUsesResourceAfterSDKRetriedReset(t *testing.T) {
	s := &featureCreateScript{
		t:         t,
		creates:   []any{testFeature(time.Now()), featureAlreadyExists},
		gets:      []any{testFeature(time.Now())},
		transport: &resetFirstCreate{},
	}
	id, _, err := createTestFeature(t, s, httptransport.WithWriteTracking(t.Context()))
	require.NoError(t, err)
	assert.Equal(t, testFeatureName, id)
	assert.Equal(t, 2, s.createCount, "the SDK repeats the reset create")
	assert.Equal(t, 1, s.getCount)
}

func TestCreateRecoveryRejectsTakenNameAfterSDKRetriedReset(t *testing.T) {
	s := &featureCreateScript{
		t:         t,
		creates:   []any{featureAlreadyExists, featureAlreadyExists},
		gets:      []any{testFeature(time.Now().Add(-time.Hour))},
		transport: &resetFirstCreate{},
	}
	_, _, err := createTestFeature(t, s, httptransport.WithWriteTracking(t.Context()))
	require.ErrorContains(t, err, "feature main.default.feat exists but was not created by this deployment")
	requireStatus(t, err, 409)
}

func TestCreateRecoveryIgnoresNonTransientError(t *testing.T) {
	s := &featureCreateScript{t: t, creates: []any{featureAlreadyExists}}
	_, _, err := createTestFeature(t, s, t.Context())
	require.ErrorContains(t, err, "already exists")
	assert.Equal(t, 0, s.getCount)
}

func TestCreateRecoveryStopsOnCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	s := &featureCreateScript{t: t, creates: []any{featureTimeout}, gets: []any{featureNotFound}, onGet: cancel}
	_, _, err := createTestFeature(t, s, ctx)
	require.ErrorIs(t, err, context.Canceled)
	assert.Equal(t, 1, s.createCount)
}

func TestIsUncertainCreateError(t *testing.T) {
	ctx := t.Context()
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"504", &apierr.APIError{StatusCode: 504, ErrorCode: "DEADLINE_EXCEEDED", Message: "Storage timeout"}, true},
		{"499", &apierr.APIError{StatusCode: 499, ErrorCode: "CANCELLED"}, true},
		{
			name: "cut response body",
			err:  fmt.Errorf("response body: %w", io.ErrUnexpectedEOF),
			want: true,
		},
		{"stream reset", fmt.Errorf("response body: %w", errors.New("stream error: stream ID 5; INTERNAL_ERROR; received from peer")), true},
		{
			name: "stream reset before any response",
			err:  &url.Error{Op: "Post", URL: "https://example.test/api/2.0/x", Err: errors.New("stream error: stream ID 5; INTERNAL_ERROR; received from peer")},
			want: true,
		},
		{"499 with mapped code", &apierr.APIError{StatusCode: 499, ErrorCode: "UNKNOWN"}, true},
		{"API error quoting a stream error", &apierr.APIError{StatusCode: 400, ErrorCode: "INVALID_PARAMETER_VALUE", Message: "upstream: stream error: stream ID 1; PROTOCOL_ERROR"}, false},
		{"400", &apierr.APIError{StatusCode: 400, ErrorCode: "INVALID_PARAMETER_VALUE"}, false},
		{"409", &apierr.APIError{StatusCode: 409, ErrorCode: "ALREADY_EXISTS"}, false},
		{"other", errors.New("boom"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, isUncertainCreateError(ctx, tc.err))
		})
	}
}
