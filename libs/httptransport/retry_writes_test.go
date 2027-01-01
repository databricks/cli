package httptransport

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// bodyRecorder is scriptedTransport that answers with the given statuses, and also records the
// body of each request.
func bodyRecorder(t *testing.T, codes ...int) (http.RoundTripper, *[]string) {
	scripted, _ := scriptedTransport(t, statuses(codes...)...)
	var bodies []string
	return roundTripFunc(func(r *http.Request) (*http.Response, error) {
		data := ""
		if r.Body != nil {
			b, err := io.ReadAll(r.Body)
			require.NoError(t, err)
			data = string(b)
		}
		bodies = append(bodies, data)
		return scripted.RoundTrip(r)
	}), &bodies
}

func sendWrite(t *testing.T, rt http.RoundTripper, method, path string, body io.Reader) int {
	resp, err := sendTo(t, env.Set(t.Context(), retry.IntervalMsVariable, "1"), rt, method, path, body)
	require.NoError(t, err)
	defer resp.Body.Close()
	return resp.StatusCode
}

func TestRetryReadsRepeatsIdempotentWrites(t *testing.T) {
	for _, tc := range []struct {
		name     string
		method   string
		path     string
		statuses []int
		want     int
		attempts int
	}{
		{
			name:     "mkdirs answered with 504",
			method:   http.MethodPost,
			path:     "/api/2.0/workspace/mkdirs",
			statuses: []int{504, 200},
			want:     200,
			attempts: 2,
		},
		{
			name:     "secret put answered with 500 twice",
			method:   http.MethodPost,
			path:     "/api/2.0/secrets/put",
			statuses: []int{500, 502, 200},
			want:     200,
			attempts: 3,
		},
		{
			name:     "permissions replaced",
			method:   http.MethodPut,
			path:     "/api/2.0/permissions/jobs/123",
			statuses: []int{500, 200},
			want:     200,
			attempts: 2,
		},
		{
			name:     "dashboard published",
			method:   http.MethodPost,
			path:     "/api/2.0/lakeview/dashboards/abc/published",
			statuses: []int{504, 200},
			want:     200,
			attempts: 2,
		},
		{
			name:     "a create is not repeated",
			method:   http.MethodPost,
			path:     "/api/2.2/jobs/create",
			statuses: []int{504},
			want:     504,
			attempts: 1,
		},
		{
			name:     "a delete that returns an operation is not repeated",
			method:   http.MethodDelete,
			path:     "/api/2.0/postgres/projects/x",
			statuses: []int{500},
			want:     500,
			attempts: 1,
		},
		{
			name:     "a listed delete is repeated",
			method:   http.MethodDelete,
			path:     "/api/2.1/unity-catalog/schemas/main.s",
			statuses: []int{502, 200},
			want:     200,
			attempts: 2,
		},
		{
			name:     "a permissions update is not repeated",
			method:   http.MethodPatch,
			path:     "/api/2.0/permissions/jobs/123",
			statuses: []int{500},
			want:     500,
			attempts: 1,
		},
		{
			name:     "an error that is not transient",
			method:   http.MethodPost,
			path:     "/api/2.0/workspace/mkdirs",
			statuses: []int{400},
			want:     400,
			attempts: 1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base, bodies := bodyRecorder(t, tc.statuses...)
			cfg := &config.Config{HTTPTransport: base}
			RetryReads(cfg)

			status := sendWrite(t, cfg.HTTPTransport, tc.method, tc.path, strings.NewReader(`{"path":"/a"}`))
			assert.Equal(t, tc.want, status)
			require.Len(t, *bodies, tc.attempts)
			for _, body := range *bodies {
				assert.JSONEq(t, `{"path":"/a"}`, body, "every attempt sends the whole body")
			}
		})
	}
}

func TestRetryReadsLeavesWritesWithoutReplayableBody(t *testing.T) {
	base, bodies := bodyRecorder(t, 504)
	cfg := &config.Config{HTTPTransport: base}
	RetryReads(cfg)

	// io.NopCloser hides the reader's type, so the request has no GetBody.
	status := sendWrite(t, cfg.HTTPTransport, http.MethodPost, "/api/2.0/workspace/mkdirs", io.NopCloser(strings.NewReader(`{"path":"/a"}`)))
	assert.Equal(t, 504, status)
	assert.Len(t, *bodies, 1)
}

func TestRetryReadsLeavesWritesInsideRetryWithToIt(t *testing.T) {
	base, bodies := bodyRecorder(t, 504, 504, 200)
	cfg := &config.Config{HTTPTransport: base}
	RetryReads(cfg)

	ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
	_, err := retry.With(ctx, retry.IsTransient, func(ctx context.Context) (struct{}, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://example.test/api/2.0/workspace/mkdirs", strings.NewReader("{}"))
		require.NoError(t, err)
		resp, err := cfg.HTTPTransport.RoundTrip(req)
		require.NoError(t, err)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return struct{}{}, &apierr.APIError{StatusCode: http.StatusGatewayTimeout}
		}
		return struct{}{}, nil
	})
	require.NoError(t, err)
	// One request per With attempt, not three.
	assert.Len(t, *bodies, 3)
}

func TestRetryReadsTreatsARetriedPostDeleteThatFindsNothingAsDone(t *testing.T) {
	// The first attempt deleted the file, but its answer was lost to a 504.
	base, bodies := bodyRecorder(t, 504, 404)
	cfg := &config.Config{HTTPTransport: RetriedDelete(base, nil)}
	RetryReads(cfg)

	status := sendWrite(t, cfg.HTTPTransport, http.MethodPost, "/api/2.0/workspace/delete", strings.NewReader(`{"path":"/a"}`))
	assert.Equal(t, 200, status)
	assert.Len(t, *bodies, 2)
}

func TestRetriedDeleteKeysPostDeletesByBody(t *testing.T) {
	// A 504 on deleting /a says nothing about /b.
	base, _ := bodyRecorder(t, 504, 404)
	rt := RetriedDelete(base, nil)

	status := sendWrite(t, rt, http.MethodPost, "/api/2.0/workspace/delete", strings.NewReader(`{"path":"/a"}`))
	assert.Equal(t, 504, status)
	status = sendWrite(t, rt, http.MethodPost, "/api/2.0/workspace/delete", strings.NewReader(`{"path":"/b"}`))
	assert.Equal(t, 404, status)
}

func TestRetryReadsTreatsADeleteThatFindsNothingAfterACutOffResponseAsDone(t *testing.T) {
	// The first attempt deleted the target, but its response was cut off.
	base, received := scriptedTransport(t,
		scriptedResponse{status: 200, body: `{"done": true}`, contentType: "application/json", cut: true},
		scriptedResponse{status: 404, body: `{"error_code": "RESOURCE_DOES_NOT_EXIST"}`},
	)
	cfg := &config.Config{HTTPTransport: base}
	RetryReads(cfg)

	status := sendWrite(t, cfg.HTTPTransport, http.MethodDelete, "/api/2.0/alerts/123", nil)
	assert.Equal(t, 200, status)
	assert.Len(t, *received, 2)
}

func TestRetryReadsDeleteRewrite(t *testing.T) {
	notFound := scriptedResponse{status: 404, body: `{"error_code": "RESOURCE_DOES_NOT_EXIST"}`}
	for _, tc := range []struct {
		name      string
		responses []scriptedResponse
		want      int
	}{
		{
			name:      "a 404 after a 500 is done",
			responses: []scriptedResponse{{status: 500}, notFound},
			want:      200,
		},
		{
			name: "a 404 the SDK retries says nothing about the target",
			responses: []scriptedResponse{
				{status: 500},
				{status: 404, body: `{"message": "Unknown worker environment"}`},
			},
			want: 404,
		},
		{
			name: "a 404 after a cut-off 404 is still not found",
			responses: []scriptedResponse{
				{status: 404, body: `{"error_code": "RESOURCE_DOES_NOT_EXIST"}`, contentType: "application/json", cut: true},
				notFound,
			},
			want: 404,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base, _ := scriptedTransport(t, tc.responses...)
			cfg := &config.Config{HTTPTransport: base}
			RetryReads(cfg)
			assert.Equal(t, tc.want, sendWrite(t, cfg.HTTPTransport, http.MethodDelete, "/api/2.0/alerts/123", nil))
		})
	}
}

func TestRetryReadsLeavesWritesTheCallerRetriesButNotItsReads(t *testing.T) {
	// A bundle update repeats its writes with retry.With, but not the polls it makes along the way.
	base, bodies := bodyRecorder(t, 500, 500, 200)
	cfg := &config.Config{HTTPTransport: base}
	RetryReads(cfg)
	ctx := retry.WithWritesRetried(env.Set(t.Context(), retry.IntervalMsVariable, "1"))

	resp, err := sendTo(t, ctx, cfg.HTTPTransport, http.MethodPost, "/api/2.2/jobs/reset", strings.NewReader("{}"))
	require.NoError(t, err)
	resp.Body.Close()
	assert.Equal(t, 500, resp.StatusCode)
	assert.Len(t, *bodies, 1, "the write is left to the caller")

	resp, err = sendTo(t, ctx, cfg.HTTPTransport, http.MethodGet, "/api/2.2/jobs/get", nil)
	require.NoError(t, err)
	resp.Body.Close()
	assert.Equal(t, 200, resp.StatusCode)
	assert.Len(t, *bodies, 3, "the read is retried")
}

func TestRetryReadsRetriesTheReadsOfARetriedDelete(t *testing.T) {
	// A delete that first checks that its target exists, as the DBFS filer does. A one-off 500 on
	// that check is retried by the transport, so the delete reports the missing target rather than
	// taking it for one that an earlier attempt deleted.
	base, received := scriptedTransport(t, statuses(500, 404)...)
	cfg := &config.Config{HTTPTransport: base}
	RetryReads(cfg)
	ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")

	errMissing := errors.New("missing")
	err := retry.Delete(ctx, func(err error) bool { return errors.Is(err, errMissing) }, func(ctx context.Context) error {
		resp, err := sendTo(t, ctx, cfg.HTTPTransport, http.MethodGet, "/api/2.0/dbfs/get-status", nil)
		require.NoError(t, err)
		resp.Body.Close()
		switch resp.StatusCode {
		case http.StatusOK:
			return nil
		case http.StatusNotFound:
			return errMissing
		}
		return &apierr.APIError{StatusCode: resp.StatusCode}
	})
	assert.ErrorIs(t, err, errMissing)
	assert.Len(t, *received, 2)
}
