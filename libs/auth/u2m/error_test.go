package u2m

import (
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/databricks/cli/libs/auth/storage"
	"github.com/databricks/databricks-sdk-go/httpclient"
	"github.com/stretchr/testify/assert"
	"golang.org/x/oauth2"
)

func TestNeedsLogin(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{
			name: "invalid refresh token error",
			err:  fmt.Errorf("forced token refresh: %w", error(&InvalidRefreshTokenError{errors.New("invalid")})),
			want: true,
		},
		{
			name: "missing cached token",
			err:  fmt.Errorf("cache: %w", storage.ErrNotFound),
			want: true,
		},
		{
			name: "missing refresh token",
			err:  fmt.Errorf("forced token refresh: %w", ErrMissingRefreshToken),
			want: true,
		},
		{
			name: "http 400 invalid_grant",
			err: fmt.Errorf("forced token refresh: %w", oauthError(&httpclient.HttpError{
				Response: &http.Response{StatusCode: http.StatusBadRequest},
				Message:  `{"error":"invalid_grant","error_description":"Refresh token has expired"}`,
			})),
			want: true,
		},
		{
			name: "http 401 invalid_grant",
			err: fmt.Errorf("forced token refresh: %w", oauthError(&httpclient.HttpError{
				Response: &http.Response{StatusCode: http.StatusUnauthorized},
				Message:  `{"error":"invalid_grant","error_description":"Invalid Client"}`,
			})),
			want: true,
		},
		{
			name: "retrieve error 400 invalid_grant",
			err: oauthError(&oauth2.RetrieveError{
				Response:         &http.Response{StatusCode: http.StatusBadRequest},
				ErrorCode:        "invalid_grant",
				ErrorDescription: "Refresh token has expired",
			}),
			want: true,
		},
		{
			name: "http 500 invalid_grant is transient",
			err: oauthError(&httpclient.HttpError{
				Response: &http.Response{StatusCode: http.StatusInternalServerError},
				Message:  `{"error":"invalid_grant"}`,
			}),
			want: false,
		},
		{
			name: "http 401 other oauth error",
			err: oauthError(&httpclient.HttpError{
				Response: &http.Response{StatusCode: http.StatusUnauthorized},
				Message:  `{"error":"other_error","error_description":"Databricks is down"}`,
			}),
			want: false,
		},
		{
			name: "plain error",
			err:  errors.New("boom"),
			want: false,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, NeedsLogin(c.err))
		})
	}
}
