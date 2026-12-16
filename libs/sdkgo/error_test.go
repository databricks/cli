package sdkgo

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"testing"

	sdkgoapierr "github.com/databricks/sdk-go/core/apierr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDescribeAPIError(t *testing.T) {
	postReq := &http.Request{Method: http.MethodPost, URL: &url.URL{Path: "/api/2.0/x", RawQuery: "q=1"}}
	emptyPathReq := &http.Request{Method: http.MethodGet, URL: &url.URL{}}
	emptyMethodReq := &http.Request{URL: &url.URL{Path: "/api/2.0/x"}}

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
			err:  sdkgoapierr.FromHTTP(sdkgoapierr.HTTPInput{Request: postReq, StatusCode: 403, Body: []byte(`{"error_code": "PERMISSION_DENIED", "message": "no access"}`)}),
			want: "no access",
		},
		{
			name: "empty message with request",
			err:  sdkgoapierr.FromHTTP(sdkgoapierr.HTTPInput{Request: postReq, StatusCode: 500, Body: []byte(`{"error_code": "INTERNAL_ERROR"}`)}),
			want: "API request failed with 500 Internal Server Error (INTERNAL_ERROR) from POST /api/2.0/x",
		},
		{
			name: "empty message without request",
			err:  sdkgoapierr.FromHTTP(sdkgoapierr.HTTPInput{StatusCode: 500, Body: []byte(`{"error_code": "INTERNAL_ERROR"}`)}),
			want: "API request failed with 500 Internal Server Error (INTERNAL_ERROR)",
		},
		{
			name: "legacy integer error code",
			err:  sdkgoapierr.FromHTTP(sdkgoapierr.HTTPInput{Request: postReq, StatusCode: 400, Body: []byte(`{"error_code": 400}`)}),
			want: "API request failed with 400 Bad Request (400) from POST /api/2.0/x",
		},
		{
			name: "no error code",
			err:  sdkgoapierr.FromHTTP(sdkgoapierr.HTTPInput{StatusCode: 499, Body: []byte(`{}`)}),
			want: "API request failed with 499",
		},
		{
			name: "request missing path omits endpoint",
			err:  sdkgoapierr.FromHTTP(sdkgoapierr.HTTPInput{Request: emptyPathReq, StatusCode: 500, Body: []byte(`{}`)}),
			want: "API request failed with 500 Internal Server Error",
		},
		{
			name: "request missing method omits endpoint",
			err:  sdkgoapierr.FromHTTP(sdkgoapierr.HTTPInput{Request: emptyMethodReq, StatusCode: 500, Body: []byte(`{}`)}),
			want: "API request failed with 500 Internal Server Error",
		},
		{
			name: "whitespace message",
			err:  sdkgoapierr.FromHTTP(sdkgoapierr.HTTPInput{Request: postReq, StatusCode: 500, Body: []byte(`{"message": "\n"}`)}),
			want: "API request failed with 500 Internal Server Error from POST /api/2.0/x",
		},
		{
			name: "not an HTTP error",
			err:  &sdkgoapierr.APIError{},
			want: (&sdkgoapierr.APIError{}).Error(),
		},
		{
			name: "body isn't JSON",
			err:  sdkgoapierr.FromHTTP(sdkgoapierr.HTTPInput{Request: postReq, StatusCode: 502, Body: []byte(`<html></html>`)}),
			want: "API request failed with 502 Bad Gateway from POST /api/2.0/x",
		},
		{
			name: "wrapped with own text",
			err:  fmt.Errorf("creating thing: %w", sdkgoapierr.FromHTTP(sdkgoapierr.HTTPInput{StatusCode: 500})),
			want: "creating thing: " + sdkgoapierr.FromHTTP(sdkgoapierr.HTTPInput{StatusCode: 500}).Error(),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := DescribeAPIError(tc.err)
			assert.Equal(t, tc.want, got.Error())
			assert.ErrorIs(t, got, tc.err)
		})
	}
}

func TestUnwrapTransportError(t *testing.T) {
	truncated := &url.Error{
		Op:  "Get",
		URL: "https://example.test/api/2.0/policies/clusters/get",
		Err: transportError{err: fmt.Errorf("response body: %w", io.ErrUnexpectedEOF)},
	}
	connErr := &url.Error{
		Op:  "Get",
		URL: "https://example.test/api/2.0/policies/clusters/list",
		Err: errors.New("connection refused"),
	}

	for _, tc := range []struct {
		name      string
		err       error
		want      string
		wantChain error
	}{
		{
			name:      "bare transport error drops URL prefix",
			err:       truncated,
			want:      "response body: unexpected EOF",
			wantChain: io.ErrUnexpectedEOF,
		},
		{
			name: "wrapped transport error keeps wrapper text",
			err:  fmt.Errorf("loading names: %w", truncated),
			want: `loading names: Get "https://example.test/api/2.0/policies/clusters/get": response body: unexpected EOF`,
		},
		{
			name: "non-transport url error keeps URL prefix",
			err:  connErr,
			want: `Get "https://example.test/api/2.0/policies/clusters/list": connection refused`,
		},
		{
			name: "non-url error is returned unchanged",
			err:  errors.New("boom"),
			want: "boom",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := UnwrapTransportError(tc.err)
			require.Error(t, got)
			assert.Equal(t, tc.want, got.Error())
			wantChain := tc.wantChain
			if wantChain == nil {
				wantChain = tc.err
			}
			assert.ErrorIs(t, got, wantChain)
		})
	}

	assert.NoError(t, UnwrapTransportError(nil))
}
