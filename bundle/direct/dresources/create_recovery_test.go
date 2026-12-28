package dresources

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	sdktime "github.com/databricks/databricks-sdk-go/common/types/time"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/service/ml"
	"github.com/databricks/databricks-sdk-go/service/serving"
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

// createLikeDeploy creates a resource of resourceType from state as the deploy does (see
// Adapter.Create): it repeats a retrySafe create and recovers from a create request whose outcome
// is unknown.
func createLikeDeploy[R any](t *testing.T, ctx context.Context, resourceType string, client *databricks.WorkspaceClient, state any) (string, *R, error) {
	t.Helper()
	adapter, err := NewAdapter(SupportedResources[resourceType], resourceType, client)
	require.NoError(t, err)
	id, remote, err := adapter.Create(ctx, state)
	typed, _ := remote.(*R)
	return id, typed, err
}

// createTestFeature creates a feature as the deploy does, with fast retries.
func createTestFeature(t *testing.T, s *featureCreateScript, ctx context.Context) (string, *ml.Feature, error) {
	t.Helper()
	ctx = env.Set(ctx, retry.IntervalMsVariable, "1")
	return createLikeDeploy[ml.Feature](t, ctx, "features", s.client(), &ml.Feature{FullName: testFeatureName, Description: "d"})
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
	require.EqualError(t, err, "main.default.feat exists but was not created by this deployment")
	requireStatus(t, err, 504)
}

func TestCreateRecoveryAllowsClockSkew(t *testing.T) {
	s := &featureCreateScript{t: t, creates: []any{featureTimeout}, gets: []any{testFeature(time.Now().Add(-30 * time.Second))}}
	_, _, err := createTestFeature(t, s, t.Context())
	require.NoError(t, err)
}

func TestCreateRecoveryKeepsCreateErrorMessage(t *testing.T) {
	timeout := featureError(504, "DEADLINE_EXCEEDED", "The request timed out.")
	s := &featureCreateScript{t: t, creates: []any{timeout}, gets: []any{testFeature(time.Now().Add(-time.Hour))}}
	_, _, err := createTestFeature(t, s, t.Context())
	require.EqualError(t, err, "main.default.feat exists but was not created by this deployment: The request timed out.")
	requireStatus(t, err, 504)
}

func TestCreateRecoveryRejectsResourceWithoutCreateTime(t *testing.T) {
	s := &featureCreateScript{t: t, creates: []any{featureTimeout}, gets: []any{ml.Feature{FullName: testFeatureName}}}
	_, _, err := createTestFeature(t, s, t.Context())
	require.EqualError(t, err, "main.default.feat exists but has no create time, so it is not known to be created by this deployment")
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
	id, _, err := createTestFeature(t, s, t.Context())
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
	_, _, err := createTestFeature(t, s, t.Context())
	require.ErrorContains(t, err, "main.default.feat exists but was not created by this deployment")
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

func TestIsAlreadyExistsCodeSuffix(t *testing.T) {
	for _, code := range []string{"CATALOG_ALREADY_EXISTS", "SCHEMA_ALREADY_EXISTS", "EXTERNAL_LOCATION_ALREADY_EXISTS", "TABLE_ALREADY_EXISTS"} {
		assert.True(t, IsAlreadyExists(&apierr.APIError{StatusCode: 400, ErrorCode: code}), code)
	}
	// A code that is not about an existing name is not recognized.
	assert.False(t, IsAlreadyExists(&apierr.APIError{StatusCode: 400, ErrorCode: "INVALID_PARAMETER_VALUE"}))
}

// A resource found after a timed-out create may still be settling, so recovery leaves it pending:
// the framework reads its Status before it counts as created, as for one the request made.
func TestCreateRecoveryLeavesFoundResourcePending(t *testing.T) {
	server := testserver.New(t)
	server.Handle("POST", "/api/2.0/serving-endpoints", func(req testserver.Request) any {
		return featureTimeout
	})
	server.Handle("GET", "/api/2.0/serving-endpoints/{name}", func(req testserver.Request) any {
		return serving.ServingEndpointDetailed{Name: req.Vars["name"], CreationTimestamp: time.Now().UnixMilli()}
	})
	testserver.AddDefaultHandlers(server)
	client, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "testtoken"})
	require.NoError(t, err)

	pending := false
	ctx := WithPending(env.Set(t.Context(), retry.IntervalMsVariable, "1"), &pending)
	id, _, err := createLikeDeploy[ModelServingEndpointRemote](t, ctx, "model_serving_endpoints", client, &serving.CreateServingEndpoint{Name: "ep"})

	require.NoError(t, err)
	assert.Equal(t, "ep", id)
	assert.True(t, pending)
}

// The answers without an error code of their own count as "already exists" for recovery only, not
// for the framework's wait for a deleting resource that holds the name (see IsAlreadyExists).
func TestIsAlreadyExistsForRecoveryOnly(t *testing.T) {
	for _, err := range []*apierr.APIError{
		{StatusCode: 400, ErrorCode: "BAD_REQUEST", Message: "A project with this resource name already exists in the workspace."},
		{StatusCode: 400, ErrorCode: "INVALID_PARAMETER_VALUE", Message: "Cluster Policy with name `p` already exists"},
		{StatusCode: 409, ErrorCode: "RESOURCE_CONFLICT", Message: "another pipeline has the name"},
	} {
		assert.True(t, isAlreadyExistsForRecovery(err), err.Message)
		assert.False(t, IsAlreadyExists(err), err.Message)
	}
}

// After the SDK repeats a reset create, recovery treats as "already exists" the rejections that
// have no error code of their own, as Lakebase projects, databases and roles, cluster policies and
// pipelines send them (see isAlreadyExistsForRecovery). The shapes go through the feature script,
// since the check is the same for every resource.
func TestCreateRecoveryUsesResourceAfterSDKRetriedResetRejectedWithoutACode(t *testing.T) {
	for name, rejection := range map[string]testserver.Response{
		"lakebase 400":       featureError(400, "BAD_REQUEST", "A project with this resource name already exists in the workspace."),
		"cluster policy 400": featureError(400, "INVALID_PARAMETER_VALUE", "Cluster Policy with name `feat` already exists"),
		"pipeline 409":       featureError(409, "RESOURCE_CONFLICT", "A pipeline with name 'feat' already exists."),
	} {
		t.Run(name, func(t *testing.T) {
			s := &featureCreateScript{
				t:         t,
				creates:   []any{testFeature(time.Now()), rejection},
				gets:      []any{testFeature(time.Now())},
				transport: &resetFirstCreate{},
			}
			id, _, err := createTestFeature(t, s, t.Context())
			require.NoError(t, err)
			assert.Equal(t, testFeatureName, id)
			assert.Equal(t, 2, s.createCount, "the SDK repeats the reset create")
			assert.Equal(t, 1, s.getCount)
		})
	}
}

// Recovery's repeated create counts the same rejections as "already exists": the resource the
// timed-out request made became visible after the first lookup, and the next lookup finds it.
func TestCreateRecoveryRepeatRejectedWithoutACodeLooksAgain(t *testing.T) {
	for name, rejection := range map[string]testserver.Response{
		"lakebase 400":       featureError(400, "BAD_REQUEST", "A project with this resource name already exists in the workspace."),
		"cluster policy 400": featureError(400, "INVALID_PARAMETER_VALUE", "Cluster Policy with name `feat` already exists"),
		"pipeline 409":       featureError(409, "RESOURCE_CONFLICT", "A pipeline with name 'feat' already exists."),
	} {
		t.Run(name, func(t *testing.T) {
			s := &featureCreateScript{
				t:       t,
				creates: []any{featureTimeout, rejection},
				gets:    []any{featureNotFound, testFeature(time.Now())},
			}
			id, _, err := createTestFeature(t, s, t.Context())
			require.NoError(t, err)
			assert.Equal(t, testFeatureName, id)
			assert.Equal(t, 2, s.createCount)
			assert.Equal(t, 2, s.getCount)
		})
	}
}
