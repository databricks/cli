package pipelines

import (
	"net/http"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/sdkgo"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/service/pipelines"
	pipelinesv2 "github.com/databricks/sdk-go/pipelines/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLooksLikeUUID(t *testing.T) {
	assert.True(t, looksLikeUUID("a12cd3e4-0ab1-1abc-1a2b-1a2bcd3e4f05"))
}

func TestLooksLikeUUID_resourceName(t *testing.T) {
	assert.False(t, looksLikeUUID("my-pipeline-key"))
}

func TestWaitForStartedUpdate_failedUpdateWhoseErrorEventsTimeOut(t *testing.T) {
	server := testserver.New(t)
	// The handler of the read that the timeout cuts off can still run when the wait returns.
	var mu sync.Mutex
	var queries []url.Values
	server.Handle("GET", "/api/2.0/pipelines/p1/events", func(req testserver.Request) any {
		mu.Lock()
		queries = append(queries, req.URL.Query())
		mu.Unlock()
		if req.URL.Query().Get("filter") == `update_id = 'u1' AND level='ERROR'` {
			<-req.Context.Done()
			return nil
		}
		return pipelines.ListPipelineEventsResponse{}
	})
	server.Handle("GET", "/api/2.0/pipelines/p1/updates/u1", func(req testserver.Request) any {
		update := &pipelines.UpdateInfo{State: pipelines.UpdateInfoStateFailed}
		return pipelines.GetUpdateResponse{Update: update}
	})
	cfg := &databricks.Config{Host: server.URL, Token: "token"}
	w, err := databricks.NewWorkspaceClient(cfg)
	require.NoError(t, err)
	ctx := cmdio.MockDiscard(t.Context())

	err = waitForStartedUpdate(ctx, w, "p1", "u1", 500*time.Millisecond)

	assert.EqualError(t, err, "update u1 failed; its error details could not be "+
		"retrieved within the 500ms timeout")
	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, []url.Values{
		{"filter": {"update_id = 'u1'"}, "max_results": {"100"}},
		{"filter": {"update_id = 'u1' AND level='ERROR'"}, "max_results": {"100"}},
	}, queries)
}

// newModularPipelinesClient returns an sdk-go pipelines client of the test server's
// workspace.
func newModularPipelinesClient(t *testing.T, server *testserver.Server) *pipelinesv2.Client {
	cfg := &config.Config{Host: server.URL, Token: "token"}
	require.NoError(t, cfg.EnsureResolved())
	c, err := sdkgo.NewClient(t.Context(), cfg, pipelinesv2.NewClient)
	require.NoError(t, err)
	return c
}

// eventsPage is a response of List Pipeline Events with events of the given IDs.
func eventsPage(nextPageToken string, ids ...string) map[string]any {
	var events []map[string]string
	for _, id := range ids {
		events = append(events, map[string]string{"id": id})
	}
	return map[string]any{"events": events, "next_page_token": nextPageToken}
}

func TestModularEventsStopsWhenTheLoopEnds(t *testing.T) {
	server := testserver.New(t)
	requests := 0
	server.Handle("GET", "/api/2.0/pipelines/p1/events", func(req testserver.Request) any {
		requests++
		return eventsPage("page-2", "e1", "e2")
	})
	c := newModularPipelinesClient(t, server)
	req := pipelinesv2.ListPipelineEventsRequest{PipelineId: new("p1")}

	var ids []string
	for event, err := range modularEvents(t.Context(), c, req) {
		require.NoError(t, err)
		ids = append(ids, *event.Id)
		break
	}

	assert.Equal(t, []string{"e1"}, ids)
	assert.Equal(t, 1, requests)
}

func TestModularEventsEndsAtAnEmptyPageToken(t *testing.T) {
	server := testserver.New(t)
	var queries []url.Values
	server.Handle("GET", "/api/2.0/pipelines/p1/events", func(req testserver.Request) any {
		queries = append(queries, req.URL.Query())
		if req.URL.Query().Get("page_token") == "" {
			return eventsPage("page-2", "e1")
		}
		return eventsPage("", "e2")
	})
	c := newModularPipelinesClient(t, server)
	req := pipelinesv2.ListPipelineEventsRequest{
		PipelineId: new("p1"),
		Filter:     new("level='INFO'"),
		MaxResults: new(1),
	}

	var ids []string
	for event, err := range modularEvents(t.Context(), c, req) {
		require.NoError(t, err)
		ids = append(ids, *event.Id)
	}

	assert.Equal(t, []string{"e1", "e2"}, ids)
	assert.Equal(t, []url.Values{
		{"filter": {"level='INFO'"}, "max_results": {"1"}},
		{"page_token": {"page-2"}, "max_results": {"1"}},
	}, queries)
}

// The SDK reports a context that ends during its retry backoff with the last API error, not the context error.
func TestWaitForStartedUpdate_timeoutDuringRetryBackoff(t *testing.T) {
	server := testserver.New(t)
	server.Handle("GET", "/api/2.0/pipelines/{pipeline_id}/events", func(req testserver.Request) any {
		return map[string]any{"events": []any{}}
	})
	server.Handle("GET", "/api/2.0/pipelines/{pipeline_id}/updates/{update_id}", func(req testserver.Request) any {
		return testserver.Response{
			StatusCode: http.StatusTooManyRequests,
			Headers:    http.Header{"Retry-After": []string{"1"}},
			Body:       map[string]any{"error_code": "REQUEST_LIMIT_EXCEEDED", "message": "slow down"},
		}
	})
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
	require.NoError(t, err)
	ctx := cmdio.MockDiscard(t.Context())

	err = waitForStartedUpdate(ctx, w, "p1", "u1", 200*time.Millisecond)

	assert.EqualError(t, err, "stopped waiting for update u1 after 200ms; the update was not canceled. Check its state with: databricks pipelines get-update p1 u1")
}
