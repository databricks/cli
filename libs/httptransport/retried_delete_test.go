package httptransport

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// scriptedTransport answers each request with the next of its responses; a zero status is an error.
type scriptedTransport struct {
	statuses []int
}

func (s *scriptedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	status := s.statuses[0]
	s.statuses = s.statuses[1:]
	if status == 0 {
		return nil, errors.New("connection reset by peer")
	}
	return &http.Response{
		StatusCode: status,
		Body:       io.NopCloser(strings.NewReader(`{"error_code":"RESOURCE_DOES_NOT_EXIST"}`)),
		Request:    req,
	}, nil
}

// roundTrip sends a request through rt and returns its status, or 0 for an error.
func roundTrip(t *testing.T, rt http.RoundTripper, method, url string) int {
	req, err := http.NewRequestWithContext(t.Context(), method, url, nil)
	require.NoError(t, err)
	resp, err := rt.RoundTrip(req)
	if err != nil {
		return 0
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
