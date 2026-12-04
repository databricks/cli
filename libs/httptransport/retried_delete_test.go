package httptransport

import (
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Statuses that scriptedTransport answers with an error instead of a response.
const (
	statusReset   = 0
	statusRefused = -1
	// statusProxyRefused is a refused connection to the HTTPS_PROXY.
	statusProxyRefused = -3
)

// Error responses that the SDK retries whatever their status.
const (
	// statusTransientNotFound is a 404 whose message the SDK treats as transient.
	statusTransientNotFound = -2
	// statusTransientBadRequest is a 400 whose message the SDK treats as transient.
	statusTransientBadRequest = -4
	// statusThrottledBadRequest is a 400 whose error code the SDK maps to 429.
	statusThrottledBadRequest = -5
)

// scriptedTransport answers each request with the next of its responses.
type scriptedTransport struct {
	statuses []int
}

func (s *scriptedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	status := s.statuses[0]
	s.statuses = s.statuses[1:]
	switch status {
	case statusReset:
		return nil, errors.New("connection reset by peer")
	case statusRefused:
		return nil, &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}
	case statusProxyRefused:
		return nil, &net.OpError{Op: "proxyconnect", Net: "tcp", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}
	}
	body := `{"error_code":"RESOURCE_DOES_NOT_EXIST"}`
	switch status {
	case statusTransientNotFound:
		status = http.StatusNotFound
		body = `{"message":"Unknown worker environment"}`
	case statusTransientBadRequest:
		status = http.StatusBadRequest
		body = `{"error_code":"INVALID_STATE","message":"Workspace does not have any associated worker environments"}`
	case statusThrottledBadRequest:
		status = http.StatusBadRequest
		body = `{"error_code":"REQUEST_LIMIT_EXCEEDED","message":"Too many requests"}`
	}
	return &http.Response{
		StatusCode: status,
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    req,
	}, nil
}

// roundTrip sends a request through rt and returns its status, or statusReset for an error.
func roundTrip(t *testing.T, rt http.RoundTripper, method, url string) int {
	req, err := http.NewRequestWithContext(t.Context(), method, url, nil)
	require.NoError(t, err)
	resp, err := rt.RoundTrip(req)
	if err != nil {
		return statusReset
	}
	defer resp.Body.Close()
	return resp.StatusCode
}

func TestRetriedDelete(t *testing.T) {
	tests := []struct {
		name     string
		method   string
		statuses []int
		want     []int
	}{
		{
			name:     "404 after reset",
			method:   http.MethodDelete,
			statuses: []int{0, 404},
			want:     []int{0, 200},
		},
		{
			name:     "404 after 504",
			method:   http.MethodDelete,
			statuses: []int{504, 404},
			want:     []int{504, 200},
		},
		{
			name:     "404 on first attempt",
			method:   http.MethodDelete,
			statuses: []int{404},
			want:     []int{404},
		},
		{
			name:     "404 after 429",
			method:   http.MethodDelete,
			statuses: []int{429, 404},
			want:     []int{429, 404},
		},
		{
			name:     "404 after reset and 429",
			method:   http.MethodDelete,
			statuses: []int{0, 429, 404},
			want:     []int{0, 429, 200},
		},
		{
			name:     "404 after 504 and refused connection",
			method:   http.MethodDelete,
			statuses: []int{504, statusRefused, 404},
			want:     []int{504, 0, 200},
		},

		{
			name:     "404 after refused connection",
			method:   http.MethodDelete,
			statuses: []int{statusRefused, 404},
			want:     []int{0, 404},
		},
		{
			name:     "404 after refused proxy connection",
			method:   http.MethodDelete,
			statuses: []int{statusProxyRefused, 404},
			want:     []int{0, 404},
		},
		{
			name:     "404 after 500",
			method:   http.MethodDelete,
			statuses: []int{500, 404},
			want:     []int{500, 200},
		},
		{
			name:     "transient 404 after 504 is left to the SDK to retry",
			method:   http.MethodDelete,
			statuses: []int{504, statusTransientNotFound, 404},
			want:     []int{504, 404, 200},
		},
		{
			name:     "transient 400 after reset is left to the SDK to retry",
			method:   http.MethodDelete,
			statuses: []int{statusReset, statusTransientBadRequest, 404},
			want:     []int{0, 400, 200},
		},
		{
			name:     "400 with a throttling error code after reset is left to the SDK to retry",
			method:   http.MethodDelete,
			statuses: []int{statusReset, statusThrottledBadRequest, 404},
			want:     []int{0, 400, 200},
		},
		{
			name:     "404 after 504 and a 400 the SDK does not retry",
			method:   http.MethodDelete,
			statuses: []int{504, 400, 404},
			want:     []int{504, 400, 404},
		},
		{
			name:     "404 after 408",
			method:   http.MethodDelete,
			statuses: []int{408, 404},
			want:     []int{408, 200},
		},
		{
			name:     "404 after a success",
			method:   http.MethodDelete,
			statuses: []int{200, 404},
			want:     []int{200, 404},
		},
		{
			name:     "404 on a later delete after a recovered one",
			method:   http.MethodDelete,
			statuses: []int{0, 200, 404},
			want:     []int{0, 200, 404},
		},
		{
			name:     "GET",
			method:   http.MethodGet,
			statuses: []int{0, 404},
			want:     []int{0, 404},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rt := RetriedDelete(&scriptedTransport{statuses: tc.statuses}, nil)
			var got []int
			for range tc.statuses {
				got = append(got, roundTrip(t, rt, tc.method, "https://host/api/2.0/repos/1"))
			}
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestRetriedDeleteKeysByURL(t *testing.T) {
	rt := RetriedDelete(&scriptedTransport{statuses: []int{0, 404}}, nil)
	assert.Equal(t, 0, roundTrip(t, rt, http.MethodDelete, "https://host/api/2.0/repos/1"))
	assert.Equal(t, 404, roundTrip(t, rt, http.MethodDelete, "https://host/api/2.0/repos/2"))
}

func TestRetriedDeleteSuccessBody(t *testing.T) {
	rt := RetriedDelete(&scriptedTransport{statuses: []int{504, 404}}, nil)
	assert.Equal(t, 504, roundTrip(t, rt, http.MethodDelete, "https://host/api/2.0/repos/1"))

	req, err := http.NewRequestWithContext(t.Context(), http.MethodDelete, "https://host/api/2.0/repos/1", nil)
	require.NoError(t, err)
	resp, err := rt.RoundTrip(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.JSONEq(t, `{}`, string(body))
}
