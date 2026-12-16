package aircmd

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"testing"

	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/common"
	"github.com/stretchr/testify/assert"
)

func newEmptyMessageAPIError(message, code string) *apierr.APIError {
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
		{
			name: "not an API error",
			err:  errors.New("boom"),
			want: "boom",
		},
		{
			name: "has a message",
			err:  newEmptyMessageAPIError("no access", "PERMISSION_DENIED"),
			want: "no access",
		},
		{
			name: "empty message",
			err:  newEmptyMessageAPIError("", "INTERNAL_ERROR"),
			want: "API request failed with 500 Internal Server Error (INTERNAL_ERROR) from POST /api/2.0/x",
		},
		{
			name: "no error code",
			err:  newEmptyMessageAPIError("", "<nil>"),
			want: "API request failed with 500 Internal Server Error from POST /api/2.0/x",
		},
		{
			name: "whitespace message",
			err:  newEmptyMessageAPIError("\n", ""),
			want: "API request failed with 500 Internal Server Error from POST /api/2.0/x",
		},
		{
			name: "wrapped with own text",
			err:  fmt.Errorf("creating thing: %w", newEmptyMessageAPIError("", "")),
			want: "creating thing: ",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := describeEmptyAPIError(tc.err)
			assert.Equal(t, tc.want, got.Error())
			assert.ErrorIs(t, got, tc.err)
		})
	}
	assert.NoError(t, describeEmptyAPIError(nil))
}
