package root

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"testing"

	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/common"
	sdkgoapierr "github.com/databricks/sdk-go/core/apierr"
	"github.com/stretchr/testify/assert"
)

func newAPIError(message, code string) *apierr.APIError {
	req := &http.Request{Method: http.MethodPost, URL: &url.URL{Path: "/api/2.0/x", RawQuery: "q=1"}}
	return &apierr.APIError{
		Message:         message,
		ErrorCode:       code,
		StatusCode:      500,
		ResponseWrapper: &common.ResponseWrapper{Response: &http.Response{Request: req}},
	}
}

func TestDescribeEmptyAPIError(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"not an API error", errors.New("boom"), "boom"},
		{"has a message", newAPIError("no access", "PERMISSION_DENIED"), "no access"},
		{"empty message", newAPIError("", "INTERNAL_ERROR"), "API request failed with 500 Internal Server Error (INTERNAL_ERROR) from POST /api/2.0/x"},
		{"no error code", newAPIError("", "<nil>"), "API request failed with 500 Internal Server Error from POST /api/2.0/x"},
		{"whitespace message", newAPIError("\n", ""), "API request failed with 500 Internal Server Error from POST /api/2.0/x"},
		{"wrapped with own text", fmt.Errorf("creating thing: %w", newAPIError("", "")), "creating thing: "},
		{"wrapped without own text", fmt.Errorf("%w", newAPIError("", "INTERNAL_ERROR")), "API request failed with 500 Internal Server Error (INTERNAL_ERROR) from POST /api/2.0/x"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := describeEmptyAPIError(tc.err)
			assert.Equal(t, tc.want, got.Error())
			assert.ErrorIs(t, got, tc.err)
		})
	}
}

func TestDescribeEmptyAPIErrorWithoutRequest(t *testing.T) {
	err := &apierr.APIError{StatusCode: 499}
	assert.Equal(t, "API request failed with 499", describeEmptyAPIError(err).Error())
}

func TestDescribeSDKGoAPIError(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{
			name: "not an API error",
			err:  errors.New("boom"),
			want: "boom",
		},
		{
			name: "has a message",
			err:  sdkgoapierr.FromHTTPError(403, nil, []byte(`{"error_code": "PERMISSION_DENIED", "message": "no access"}`)),
			want: "no access",
		},
		{
			name: "empty message",
			err:  sdkgoapierr.FromHTTPError(500, nil, []byte(`{"error_code": "INTERNAL_ERROR"}`)),
			want: "API request failed with 500 Internal Server Error (INTERNAL_ERROR)",
		},
		{
			name: "legacy integer error code",
			err:  sdkgoapierr.FromHTTPError(400, nil, []byte(`{"error_code": 400}`)),
			want: "API request failed with 400 Bad Request (400)",
		},
		{
			name: "no error code",
			err:  sdkgoapierr.FromHTTPError(499, nil, []byte(`{}`)),
			want: "API request failed with 499",
		},
		{
			name: "whitespace message",
			err:  sdkgoapierr.FromHTTPError(500, nil, []byte(`{"message": "\n"}`)),
			want: "API request failed with 500 Internal Server Error",
		},
		{
			name: "body isn't JSON",
			err:  sdkgoapierr.FromHTTPError(502, nil, []byte(`<html></html>`)),
			want: "API request failed with 502 Bad Gateway",
		},
		{
			name: "wrapped with own text",
			err:  fmt.Errorf("creating thing: %w", sdkgoapierr.FromHTTPError(500, nil, nil)),
			want: "creating thing: " + sdkgoapierr.FromHTTPError(500, nil, nil).Error(),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := describeSDKGoAPIError(tc.err)
			assert.Equal(t, tc.want, got.Error())
			assert.ErrorIs(t, got, tc.err)
		})
	}
}
