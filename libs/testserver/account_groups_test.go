package testserver

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAccountGroupsList(t *testing.T) {
	workspace := NewFakeWorkspace("http://test.test", "token")
	for _, name := range []string{"alpha", "beta", "gamma"} {
		response := workspace.AccountGroupsCreate(Request{Body: []byte(`{"displayName": "` + name + `"}`)})
		require.Equal(t, 0, response.StatusCode)
	}

	tests := []struct {
		name           string
		query          string
		wantStartIndex int64
		wantNames      []string
	}{
		{
			name:           "no parameters lists every group",
			wantStartIndex: 1,
			wantNames:      []string{"alpha", "beta", "gamma"},
		},
		{
			name:           "startIndex and count select a page",
			query:          "startIndex=2&count=1",
			wantStartIndex: 2,
			wantNames:      []string{"beta"},
		},
		{
			name:           "startIndex below 1 means 1",
			query:          "startIndex=0&count=2",
			wantStartIndex: 1,
			wantNames:      []string{"alpha", "beta"},
		},
		{
			name:           "negative count means 0",
			query:          "count=-1",
			wantStartIndex: 1,
		},
		{
			name:           "count past the end stops at the last group",
			query:          "startIndex=2&count=9223372036854775807",
			wantStartIndex: 2,
			wantNames:      []string{"beta", "gamma"},
		},
		{
			name:           "startIndex past the end gives an empty page",
			query:          "startIndex=5",
			wantStartIndex: 5,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			response := workspace.AccountGroupsList(Request{URL: &url.URL{RawQuery: tc.query}})
			require.Equal(t, 0, response.StatusCode)
			resp, ok := response.Body.(iam.ListAccountGroupsResponse)
			require.True(t, ok)
			var names []string
			for _, group := range resp.Resources {
				names = append(names, group.DisplayName)
			}
			assert.Equal(t, tc.wantNames, names)
			assert.Equal(t, tc.wantStartIndex, resp.StartIndex)
			assert.Equal(t, int64(len(tc.wantNames)), resp.ItemsPerPage)
			assert.Equal(t, int64(3), resp.TotalResults)
		})
	}
}

func TestAccountGroupsListRejectsNonIntegerParameters(t *testing.T) {
	workspace := NewFakeWorkspace("http://test.test", "token")
	for _, query := range []string{"count=abc", "startIndex=1.5"} {
		response := workspace.AccountGroupsList(Request{URL: &url.URL{RawQuery: query}})
		assert.Equal(t, http.StatusBadRequest, response.StatusCode, query)
	}
}
