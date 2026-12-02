package phases

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/bundle/env"
	libsenv "github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/httpclient"
	coreapierr "github.com/databricks/sdk-go/core/apierr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type hiddenStatusCause struct {
	error
	cause error
}

// HTTPStatusCause keeps the status cause out of standard error unwrapping.
func (e hiddenStatusCause) HTTPStatusCause() error {
	return e.cause
}

func TestErrorClass(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{
			name: "not implemented",
			err:  &apierr.APIError{StatusCode: 501},
			want: errorClassUser,
		},
		{
			name: "rate limited",
			err:  &apierr.APIError{StatusCode: 429},
			want: errorClassService,
		},
		{
			name: "request timeout",
			err:  &apierr.APIError{StatusCode: 408},
			want: errorClassService,
		},
		{
			name: "wrapped server error",
			err:  fmt.Errorf("cannot create resources.jobs.foo: %w", &apierr.APIError{StatusCode: 503}),
			want: errorClassService,
		},
		{
			name: "wrapped files API server error",
			err:  fmt.Errorf("unable to import foo.whl: %w", coreapierr.FromHTTPError(503, nil, nil)),
			want: errorClassService,
		},
		{
			name: "hidden migration plan status",
			err: hiddenStatusCause{
				error: errors.New("planning failed"),
				cause: &apierr.APIError{StatusCode: 503},
			},
			want: errorClassService,
		},
		{
			name: "OAuth server error",
			err: &url.Error{
				Op:  "Post",
				URL: "https://accounts.test/oidc/v1/token",
				Err: &httpclient.HttpError{
					Response: &http.Response{StatusCode: http.StatusBadGateway},
					Message:  "Bad Gateway",
				},
			},
			want: errorClassService,
		},
		{
			name: "inactivity timeout",
			err: &url.Error{
				Op:  "Post",
				URL: "https://host.test",
				Err: errors.New("request timed out after 1m30s of inactivity"),
			},
			want: errorClassService,
		},
		{
			name: "connection lost",
			err: &url.Error{
				Op:  "Post",
				URL: "https://host.test",
				Err: errors.New("http2: client connection lost"),
			},
			want: errorClassService,
		},
		{
			name: "permission denied",
			err:  &apierr.APIError{StatusCode: 403},
			want: errorClassUser,
		},
		{
			name: "other network error",
			err: &url.Error{
				Op:  "Post",
				URL: "https://host.test",
				Err: errors.New("no such host"),
			},
			want: errorClassUser,
		},
		{
			name: "not an API error",
			err:  errors.New("reference does not exist"),
			want: errorClassUser,
		},
		{
			name: "no error to inspect",
			want: errorClassUser,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, errorClass(c.err))
		})
	}
}

func TestWriteDeployResultOnExitClassifiesAllLoggedErrors(t *testing.T) {
	cases := []struct {
		name   string
		causes []error
		want   string
	}{
		{
			name: "service then user API error",
			causes: []error{
				&apierr.APIError{StatusCode: 503},
				&apierr.APIError{StatusCode: 400},
			},
			want: errorClassUser,
		},
		{
			name: "user API error then service",
			causes: []error{
				&apierr.APIError{StatusCode: 400},
				&apierr.APIError{StatusCode: 503},
			},
			want: errorClassUser,
		},
		{
			name: "service and plain error",
			causes: []error{
				&apierr.APIError{StatusCode: 503},
				errors.New("reference does not exist"),
			},
			want: errorClassUser,
		},
		{
			name: "only service errors",
			causes: []error{
				&apierr.APIError{StatusCode: 503},
				&apierr.APIError{StatusCode: 502},
			},
			want: errorClassService,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "result.json")
			ctx := libsenv.Set(logdiag.InitContext(t.Context()), env.AutoDeployResultFileVariable, path)
			logdiag.SetCollect(ctx, true)
			for _, cause := range c.causes {
				logdiag.LogError(ctx, cause)
			}

			var retErr error
			WriteDeployResultOnExit(ctx, &retErr)

			data, err := os.ReadFile(path)
			require.NoError(t, err)
			assert.JSONEq(t, `{"error_class":"`+c.want+`"}`, string(data))
		})
	}
}

func TestWriteDeployResultOnExitReportsPanicAsService(t *testing.T) {
	path := filepath.Join(t.TempDir(), "result.json")
	ctx := libsenv.Set(logdiag.InitContext(t.Context()), env.AutoDeployResultFileVariable, path)

	assert.PanicsWithValue(t, "boom", func() {
		var retErr error
		defer WriteDeployResultOnExit(ctx, &retErr)
		panic("boom")
	})

	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.JSONEq(t, `{"error_class": "SERVICE"}`, string(data))
}

func TestWriteDeployResultOnExitClassifiesReturnedErrorWithoutLoggedDiagnostic(t *testing.T) {
	path := filepath.Join(t.TempDir(), "result.json")
	ctx := libsenv.Set(logdiag.InitContext(t.Context()), env.AutoDeployResultFileVariable, path)

	retErr := fmt.Errorf("cannot create resources.jobs.foo: %w", &apierr.APIError{StatusCode: 503})
	WriteDeployResultOnExit(ctx, &retErr)

	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.JSONEq(t, `{"error_class": "SERVICE"}`, string(data))
}
