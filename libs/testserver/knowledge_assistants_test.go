package testserver

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAgentListRejectsInvalidPageSize(t *testing.T) {
	for _, size := range []string{"abc", "", "-1", "0"} {
		req := Request{URL: &url.URL{RawQuery: "page_size=" + size}}
		resp := agentList(req, "examples", []int{1})
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode, size)
		assert.Equal(t, map[string]string{
			"error_code": "INVALID_PARAMETER_VALUE",
			"message":    "page_size must be a positive integer",
		}, resp.Body, size)
	}
}

func TestAgentListDefaultsAndCapsPageSize(t *testing.T) {
	items := make([]int, 101)
	for _, query := range []string{"", "page_size=101"} {
		req := Request{URL: &url.URL{RawQuery: query}}
		resp := agentList(req, "examples", items)
		require.Zero(t, resp.StatusCode, query)
		assert.Equal(t, map[string]any{
			"examples":        items[:100],
			"next_page_token": "100",
		}, resp.Body, query)
	}
}
