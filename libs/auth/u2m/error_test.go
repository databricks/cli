package u2m

import (
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/databricks/databricks-sdk-go/httpclient"
	"github.com/stretchr/testify/assert"
	"golang.org/x/oauth2"
)

func TestIsInvalidGrantError(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{
			name: "http 400 invalid_grant",
			err: &httpclient.HttpError{
				Response: &http.Response{StatusCode: http.StatusBadRequest},
				Message:  `{"error":"invalid_grant","error_description":"Refresh token has expired"}`,
			},
			want: true,
		},
		{
			name: "http 401 invalid_grant wrapped in oauthResponseError",
			err: fmt.Errorf("forced token refresh: %w", oauthError(&httpclient.HttpError{
				Response: &http.Response{StatusCode: http.StatusUnauthorized},
				Message:  `{"error":"invalid_grant","error_description":"Invalid Client"}`,
			})),
			want: true,
		},
		{
			name: "retrieve error 400 invalid_grant",
			err: &oauth2.RetrieveError{
				Response:         &http.Response{StatusCode: http.StatusBadRequest},
				ErrorCode:        "invalid_grant",
				ErrorDescription: "Refresh token has expired",
			},
			want: true,
		},
		{
			name: "http 500 invalid_grant is transient",
			err: &httpclient.HttpError{
				Response: &http.Response{StatusCode: http.StatusInternalServerError},
				Message:  `{"error":"invalid_grant"}`,
			},
			want: false,
		},
		{
			name: "http 401 other oauth error",
			err: &httpclient.HttpError{
				Response: &http.Response{StatusCode: http.StatusUnauthorized},
				Message:  `{"error":"other_error","error_description":"Databricks is down"}`,
			},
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
			assert.Equal(t, c.want, IsInvalidGrantError(c.err))
		})
	}
}
