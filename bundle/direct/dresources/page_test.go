package dresources

import (
	"math"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/knowledge"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/databricks-sdk-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPageUpdateMask(t *testing.T) {
	content := []string{"display_name", "body", "synonyms", "description"}

	tests := []struct {
		name    string
		changes deployplan.Changes
		want    []string
	}{
		{
			name:    "content fields are always written",
			changes: deployplan.Changes{"body": {Action: deployplan.Update}},
			want:    content,
		},
		{
			name:    "state is written when it changes",
			changes: deployplan.Changes{"state": {Action: deployplan.Update}},
			want:    append(append([]string{}, content...), "state"),
		},
		{
			name:    "domain is written when it changes",
			changes: deployplan.Changes{"domain": {Action: deployplan.Update}},
			want:    append(append([]string{}, content...), "domain"),
		},
		{
			name:    "owner_ids is written when it changes",
			changes: deployplan.Changes{"owner_ids": {Action: deployplan.Update}},
			want:    append(append([]string{}, content...), "owner_ids"),
		},
		{
			name: "a change that the plan skips is not written",
			changes: deployplan.Changes{
				"body":      {Action: deployplan.Update},
				"state":     {Action: deployplan.Skip, Reason: "backend_default"},
				"owner_ids": {Action: deployplan.Skip, Reason: "backend_default"},
			},
			want: content,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, pageUpdateMask(&PlanEntry{Changes: tt.changes}))
		})
	}
}

func TestPagePrepareStateTrimsTitle(t *testing.T) {
	input := &resources.Page{DisplayName: "  Chargeback  ", Body: "  body  \n"}

	state := (*ResourcePage)(nil).PrepareState(input)

	assert.Equal(t, "Chargeback", state.DisplayName)
	// The body is Markdown and is stored as is by the API.
	assert.Equal(t, "  body  \n", state.Body)
	// The config is not modified.
	assert.Equal(t, "  Chargeback  ", input.DisplayName)
}

// TestPageCreateRetryKeepsRequestID checks that a create the engine repeats after a timeout
// carries the request ID of the first attempt, so the API returns the page that attempt created
// instead of creating a second one.
func TestPageCreateRetryKeepsRequestID(t *testing.T) {
	var requestIDs []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/api/2.0/knowledge/pages" {
			http.NotFound(w, req)
			return
		}
		requestIDs = append(requestIDs, req.URL.Query().Get("request_id"))
		w.Header().Set("Content-Type", "application/json")
		if len(requestIDs) == 1 {
			w.WriteHeader(http.StatusGatewayTimeout)
			_, _ = w.Write([]byte(`{"error_code": "DEADLINE_EXCEEDED", "message": ""}`))
			return
		}
		_, _ = w.Write([]byte(`{"name": "pages/1234", "display_name": "Chargeback"}`))
	}))
	t.Cleanup(server.Close)
	client, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token", RateLimitPerSecond: math.MaxInt})
	require.NoError(t, err)

	ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
	adapter, err := NewAdapter(SupportedResources["pages"], "pages", client)
	require.NoError(t, err)
	state := &knowledge.Page{Domain: "domains/5678", DisplayName: "Chargeback"}

	id, repeated, err := doCreateLikeApply(ctx, adapter, state)
	require.NoError(t, err)
	assert.Equal(t, "1234", id)
	assert.True(t, repeated)
	require.Len(t, requestIDs, 2)
	assert.Equal(t, requestIDs[0], requestIDs[1])

	// A later create of another page gets an ID of its own.
	_, _, err = doCreateLikeApply(ctx, adapter, &knowledge.Page{Domain: "domains/5678", DisplayName: "Refund"})
	require.NoError(t, err)
	require.Len(t, requestIDs, 3)
	assert.NotEqual(t, requestIDs[0], requestIDs[2])
}
