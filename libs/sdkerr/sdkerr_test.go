package sdkerr

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"testing"

	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/common"
	sdkapierr "github.com/databricks/sdk-go/core/apierr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// classicResponseError returns the error the classic client makes of a response to req.
func classicResponseError(t *testing.T, req *http.Request, status int, header http.Header, body string) *apierr.APIError {
	resp := &http.Response{
		StatusCode: status,
		Status:     strconv.Itoa(status) + " " + http.StatusText(status),
		Header:     header,
		Request:    req,
	}
	err := apierr.GetAPIError(t.Context(), common.ResponseWrapper{
		Response:   resp,
		ReadCloser: io.NopCloser(bytes.NewReader([]byte(body))),
	})
	e, ok := errors.AsType[*apierr.APIError](err)
	require.True(t, ok)
	return e
}

func newRequest(method, path string) *http.Request {
	return &http.Request{Method: method, URL: &url.URL{Scheme: "https", Host: "w.test", Path: path}}
}

func TestAnswersAreClassicForBothSDKs(t *testing.T) {
	detailsBody := `{
		"error_code": "INVALID_PARAMETER_VALUE",
		"message": "Path must be absolute: a",
		"details": [{
			"@type": "type.googleapis.com/google.rpc.ErrorInfo",
			"reason": "RELATIVE_PATH",
			"domain": "dbfs.databricks.com",
			"metadata": {"path": "a"}
		}]
	}`
	for _, tc := range []struct {
		name        string
		status      int
		body        string
		wantMissing bool
		wantCode    string
		wantMessage string
		wantDetails apierr.ErrorDetails
	}{
		{
			name:        "404 RESOURCE_DOES_NOT_EXIST",
			status:      http.StatusNotFound,
			body:        `{"error_code": "RESOURCE_DOES_NOT_EXIST", "message": "No file at /a"}`,
			wantMissing: true,
			wantCode:    "RESOURCE_DOES_NOT_EXIST",
			wantMessage: "No file at /a",
		},
		{
			name:        "404 without a body",
			status:      http.StatusNotFound,
			wantMissing: true,
			wantMessage: "Not Found",
		},
		{
			name:        "403 PERMISSION_DENIED",
			status:      http.StatusForbidden,
			body:        `{"error_code": "PERMISSION_DENIED", "message": "No access to /a"}`,
			wantCode:    "PERMISSION_DENIED",
			wantMessage: "No access to /a",
		},
		{
			// The classic SDK maps the error code before the status, so this is missing there.
			name:        "403 RESOURCE_DOES_NOT_EXIST",
			status:      http.StatusForbidden,
			body:        `{"error_code": "RESOURCE_DOES_NOT_EXIST", "message": "No file at /a"}`,
			wantMissing: true,
			wantCode:    "RESOURCE_DOES_NOT_EXIST",
			wantMessage: "No file at /a",
		},
		{
			name:        "400 INVALID_PARAMETER_VALUE with details",
			status:      http.StatusBadRequest,
			body:        detailsBody,
			wantCode:    "INVALID_PARAMETER_VALUE",
			wantMessage: "Path must be absolute: a",
			wantDetails: apierr.ErrorDetails{ErrorInfo: &apierr.ErrorInfo{
				Reason:   "RELATIVE_PATH",
				Domain:   "dbfs.databricks.com",
				Metadata: map[string]string{"path": "a"},
			}},
		},
		{
			name:        "500 with an HTML body",
			status:      http.StatusInternalServerError,
			body:        `<html><body><pre>Worker environment not ready.</pre></body></html>`,
			wantCode:    "INTERNAL_SERVER_ERROR",
			wantMessage: "Worker environment not ready",
		},
		{
			name:        "500 with a proxy's HTML page",
			status:      http.StatusInternalServerError,
			body:        `<html><body><h1>500 Internal Server Error</h1></body></html>`,
			wantCode:    "UNKNOWN",
			wantMessage: `<html><body><h1>500 Internal Server Error</h1></body></html>`,
		},
		{
			name:     "400 with an empty JSON object",
			status:   http.StatusBadRequest,
			body:     `{}`,
			wantCode: "<nil>",
		},
		{
			name:        "legacy API 1.2 error",
			status:      http.StatusBadRequest,
			body:        `{"error_code": 400, "message": "ignored", "error": "Bad cluster ID"}`,
			wantCode:    "400",
			wantMessage: "Bad cluster ID",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			header := http.Header{"Content-Type": {"application/json"}}
			classic := classicResponseError(t, newRequest(http.MethodPost, "/api/2.0/dbfs/create"), tc.status, header, tc.body)
			modular := sdkapierr.FromHTTPError(tc.status, header, []byte(tc.body))
			for _, err := range []error{classic, modular} {
				t.Run(fmt.Sprintf("%T", err), func(t *testing.T) {
					got, ok := APIError(err)
					require.True(t, ok)
					assert.Equal(t, tc.wantMissing, IsMissing(err))
					assert.Equal(t, tc.wantMissing, got.IsMissing())
					assert.Equal(t, tc.status, got.StatusCode)
					assert.Equal(t, tc.wantCode, got.ErrorCode)
					assert.Equal(t, tc.wantMessage, got.Message)
					assert.Equal(t, tc.wantDetails, got.ErrorDetails())
					assert.Equal(t, tc.wantMessage, Classic(err).Error())
				})
			}
		})
	}
}

func TestPermissionDeniedIsNeverMissing(t *testing.T) {
	body := []byte(`{"error_code": "PERMISSION_DENIED", "message": "No access"}`)
	err := sdkapierr.FromHTTPError(http.StatusForbidden, nil, body)
	assert.False(t, IsMissing(err))
	assert.NotErrorIs(t, Classic(err), apierr.ErrNotFound)
	assert.ErrorIs(t, Classic(err), apierr.ErrPermissionDenied)
}

func TestModularErrorWithoutRecordNamesNoRequest(t *testing.T) {
	err := sdkapierr.FromHTTPError(http.StatusBadRequest, nil, []byte(`{"message": "Cluster abc does not exist", "error_code": "INVALID_PARAMETER_VALUE"}`))
	got, ok := APIError(err)
	require.True(t, ok)
	assert.Nil(t, got.ResponseWrapper.Response.Request)
	// Without its request, the classic override for clusters/get can't apply.
	assert.False(t, IsMissing(err))
}

func TestRecordedErrorGivesTheRequest(t *testing.T) {
	body := `{"message": "Cluster abc does not exist", "error_code": "INVALID_PARAMETER_VALUE"}`
	header := http.Header{"Content-Type": {"application/json"}}
	classic := classicResponseError(t, newRequest(http.MethodGet, "/api/2.1/clusters/get"), http.StatusBadRequest, header, body)
	Record(classic)

	// sdk-go keeps the header map of the response the transport hands it.
	modular := sdkapierr.FromHTTPError(http.StatusBadRequest, header, []byte(body))
	got, ok := APIError(modular)
	require.True(t, ok)
	req := got.ResponseWrapper.Response.Request
	assert.Equal(t, http.MethodGet, req.Method)
	assert.Equal(t, "https://w.test/api/2.1/clusters/get", req.URL.String())
	assert.Equal(t, "400 Bad Request", got.ResponseWrapper.Response.Status)
	// The classic override for clusters/get makes this a missing resource, as in classic.
	assert.True(t, apierr.IsMissing(classic))
	assert.True(t, IsMissing(modular))
	assert.Equal(t, classic.Message, got.Message)
	assert.Equal(t, classic.ErrorCode, got.ErrorCode)

	// An equal header map of another response is not the same response.
	other := sdkapierr.FromHTTPError(http.StatusBadRequest, header.Clone(), []byte(body))
	got, ok = APIError(other)
	require.True(t, ok)
	assert.Nil(t, got.ResponseWrapper.Response.Request)
	assert.False(t, IsMissing(other))
}

// recordClusterNotFound records the classic error of a clusters/get 400 that the classic SDK
// makes a missing resource, which takes the request, and returns sdk-go's error for it.
func recordClusterNotFound(t *testing.T) *sdkapierr.APIError {
	body := `{"message": "Cluster abc does not exist", "error_code": "INVALID_PARAMETER_VALUE"}`
	header := http.Header{}
	Record(classicResponseError(t, newRequest(http.MethodGet, "/api/2.1/clusters/get"), http.StatusBadRequest, header, body))
	return sdkapierr.FromHTTPError(http.StatusBadRequest, header, []byte(body))
}

func TestRecordKeepsTheLatestErrors(t *testing.T) {
	seen := recordClusterNotFound(t)
	unseen := recordClusterNotFound(t)
	require.True(t, IsMissing(seen))
	for range recordedErrors {
		_ = recordClusterNotFound(t)
	}

	// An error that APIError saw keeps its request after its record is dropped.
	assert.True(t, IsMissing(seen))
	got, _ := APIError(seen)
	assert.NotNil(t, got.ResponseWrapper.Response.Request)
	// One it first sees after then names no request, and the override doesn't apply.
	assert.False(t, IsMissing(unseen))
	got, _ = APIError(unseen)
	assert.Nil(t, got.ResponseWrapper.Response.Request)
}

func TestClassic(t *testing.T) {
	modular := sdkapierr.FromHTTPError(http.StatusNotFound, nil, []byte(`{"error_code": "RESOURCE_DOES_NOT_EXIST", "message": "No file at /a"}`))
	require.Equal(t, "databricks-api error: No file at /a", modular.Error())
	classic := &apierr.APIError{StatusCode: http.StatusNotFound, Message: "classic"}
	plain := errors.New("boom")

	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{
			name: "sdk-go error",
			err:  modular,
			want: "No file at /a",
		},
		{
			name: "wrapped sdk-go error",
			err:  fmt.Errorf("reading /a: %w", modular),
			want: "reading /a: No file at /a",
		},
		{
			name: "sdk-go error without a message",
			err:  sdkapierr.FromHTTPError(http.StatusNotFound, nil, nil),
			want: "Not Found",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := Classic(tc.err)
			assert.EqualError(t, got, tc.want)
			// Both errors stay reachable: the classic one first.
			assert.ErrorIs(t, got, tc.err)
			assert.ErrorIs(t, got, apierr.ErrNotFound)
			assert.Equal(t, sdkapierr.Code(tc.err), sdkapierr.Code(got))
		})
	}

	assert.ErrorIs(t, Classic(modular), apierr.ErrResourceDoesNotExist)

	// A wrapper that describes the sdk-go error in its own text renders as it did, even where
	// that text holds what reads like sdk-go's prefix. Its answers are still classic.
	empty := sdkapierr.FromHTTPError(http.StatusForbidden, nil, nil)
	described := ownTextError{msg: "stat /Volumes/c/s/v/databricks-api error: report: HTTP 403", err: empty}
	assert.Equal(t, error(described), Classic(described))
	got, ok := APIError(described)
	require.True(t, ok)
	assert.Equal(t, "Forbidden", got.Message)
	assert.ErrorIs(t, got, apierr.ErrPermissionDenied)

	for _, err := range []error{classic, plain, errors.Join(classic, modular)} {
		assert.Same(t, err, Classic(err))
	}
	// An sdk-go error that isn't about a response has no classic error.
	notHTTP := &sdkapierr.APIError{}
	assert.Same(t, error(notHTTP), Classic(notHTTP))
	_, ok = APIError(notHTTP)
	assert.False(t, ok)
	_, ok = APIError(plain)
	assert.False(t, ok)
	assert.False(t, IsMissing(plain))
}

// ownTextError describes the error it wraps with a text of its own.
type ownTextError struct {
	msg string
	err error
}

func (e ownTextError) Error() string { return e.msg }
func (e ownTextError) Unwrap() error { return e.err }
