package testserver_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/databricks/cli/libs/testserver"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIsLocalhostProbe(t *testing.T) {
	tests := []struct {
		name   string
		method string
		target string
		host   string
		want   bool
	}{
		{"localhost probe", http.MethodHead, "/", "localhost", true},
		{"localhost probe with port", http.MethodHead, "/", "localhost:8080", true},
		{"cli request to loopback ip", http.MethodGet, "/api/2.0/jobs/list", "127.0.0.1:12345", false},
		{"head to loopback ip", http.MethodHead, "/", "127.0.0.1:12345", false},
		{"get to localhost root", http.MethodGet, "/", "localhost", false},
		{"head to localhost non-root", http.MethodHead, "/api/2.0/jobs/list", "localhost", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest(tt.method, tt.target, nil)
			r.Host = tt.host
			assert.Equal(t, tt.want, testserver.IsLocalhostProbe(r))
		})
	}
}

func TestNewRequestToken(testingT *testing.T) {
	for _, testCase := range []struct {
		name          string
		authorization string
		wantToken     string
	}{
		{
			name:          "bearer",
			authorization: "Bearer caller-token",
			wantToken:     "caller-token",
		},
		{
			name: "missing",
		},
		{
			name:          "empty bearer",
			authorization: "Bearer ",
		},
		{
			name:          "lowercase prefix",
			authorization: "bearer caller-token",
		},
		{
			name:          "other scheme",
			authorization: "Basic caller-token",
		},
	} {
		testingT.Run(testCase.name, func(testingT *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "/", nil)
			request.Header.Set("Authorization", testCase.authorization)
			parsed := testserver.NewRequest(testingT, request, nil)
			assert.Equal(testingT, testCase.wantToken, parsed.Token)
		})
	}
}

func TestRequestTokenNotSerialized(testingT *testing.T) {
	encoded, err := json.Marshal(testserver.Request{Token: "private-caller-token"})
	require.NoError(testingT, err)
	assert.NotContains(testingT, string(encoded), "private-caller-token")
	assert.NotContains(testingT, string(encoded), `"Token"`)
}
