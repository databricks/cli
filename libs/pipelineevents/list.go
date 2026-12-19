// Package pipelineevents reads the events of a pipeline with List Pipeline Events
// (GET /api/2.0/pipelines/{pipeline_id}/events) on the classic SDK's client.
package pipelineevents

import (
	"context"
	"fmt"
	"net/http"

	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/cli/libs/sdkgo"
	"github.com/databricks/databricks-sdk-go/client"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/listing"
	"github.com/databricks/databricks-sdk-go/service/pipelines"
)

// page is a response of List Pipeline Events with each event decoded into T.
type page[T any] struct {
	Events        []T    `json:"events"`
	NextPageToken string `json:"next_page_token"`
}

// Iterator returns an iterator over the events that req selects, decoded into T, that
// reads one page at a time. Each request after the first sends only page_token and
// max_results: the token carries the first request's filter and order_by, and the API
// rejects a page_token beside any other field. The classic SDK's iterator sends them
// again, so its second page fails. modularEvents in cmd/workspace/pipelines pages
// sdk-go's requests by the same rule, so a change to it belongs in both.
func Iterator[T any](
	apiClient *client.DatabricksClient,
	req pipelines.ListPipelineEventsRequest,
) listing.Iterator[T] {
	getPage := func(
		ctx context.Context,
		req pipelines.ListPipelineEventsRequest,
	) (*page[T], error) {
		var resp page[T]
		path := fmt.Sprintf("/api/2.0/pipelines/%s/events", req.PipelineId)
		// The classic SDK's list methods send this User-Agent segment with each page.
		ctx = sdkgo.WithPaginationUserAgent(ctx)
		headers := auth.WorkspaceIDHeaders(apiClient.Config)
		err := apiClient.Do(ctx, http.MethodGet, path, headers, nil, req, &resp)
		return &resp, err
	}
	getItems := func(resp *page[T]) []T {
		return resp.Events
	}
	getNextReq := func(resp *page[T]) *pipelines.ListPipelineEventsRequest {
		// A page can be empty and still have a next page, so only the token ends the
		// read.
		if resp.NextPageToken == "" {
			return nil
		}
		return &pipelines.ListPipelineEventsRequest{
			PipelineId: req.PipelineId,
			PageToken:  resp.NextPageToken,
			MaxResults: req.MaxResults,
		}
	}
	return listing.NewIterator(&req, getPage, getItems, getNextReq)
}

// List returns every event that req selects, decoded into T, reading the pages as
// Iterator does.
func List[T any](
	ctx context.Context,
	cfg *config.Config,
	req pipelines.ListPipelineEventsRequest,
) ([]T, error) {
	apiClient, err := client.New(cfg)
	if err != nil {
		return nil, fmt.Errorf("failed to create API client: %w", err)
	}
	return listing.ToSlice(ctx, Iterator[T](apiClient, req))
}
