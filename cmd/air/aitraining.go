package aircmd

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/client"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/httpclient"
)

// aiTrainingWorkflowsPath is the AiTrainingService index of the caller's own AIR
// runs. It returns cheap (job_run_id, submit_time) pairs, letting `air list`
// order and page without scanning the Jobs runs/list firehose. This is called
// with a raw client.Do because the SDK does not model the AiTrainingService.
const aiTrainingWorkflowsPath = "/api/2.0/ai-training/workflows"

// aiTrainingWorkflowsPageSize is how many workloads the index scans per page.
// The server scans the whole workspace and returns only the caller's runs, so
// a larger page means fewer sequential round trips. It caps the value at its
// own read limit, and servers that predate page_size ignore it.
const aiTrainingWorkflowsPageSize = 1000

const computeOptionsPath = "/api/2.0/ai-training/compute-options"

type computeOption struct {
	HardwareAccelerator     string `json:"hardware_accelerator"`
	DisplayName             string `json:"display_name"`
	MultiNodeSupported      *bool  `json:"multi_node_supported"`
	PerNodeAcceleratorCount *int   `json:"per_node_accelerator_count"`
	LaunchStage             string `json:"launch_stage"`
}

type computeOptionsResponse struct {
	ComputeOptions []computeOption `json:"compute_options"`
}

func listWorkspaceComputeOptions(ctx context.Context, w *databricks.WorkspaceClient) ([]computeOption, error) {
	apiClient, err := client.New(w.Config)
	if err != nil {
		return nil, fmt.Errorf("failed to create API client: %w", err)
	}

	var resp computeOptionsResponse
	err = apiClient.Do(ctx, http.MethodGet, computeOptionsPath, auth.WorkspaceIDHeaders(w.Config), nil, nil, &resp)
	if err != nil {
		return nil, fmt.Errorf("failed to list compute options: %w", err)
	}
	return resp.ComputeOptions, nil
}

// workflowRef is one run from the index: its Jobs run id and submission time.
type workflowRef struct {
	jobRunID     int64
	submitTimeMs int64
}

type aiTrainingWorkflow struct {
	// job_run_id is a Jobs run id; tolerate it arriving as a JSON number or string.
	JobRunID json.Number `json:"job_run_id"`
	// submit_time is a proto Timestamp, serialized over HTTP as either an RFC3339
	// string or a {seconds, nanos} object.
	SubmitTime json.RawMessage `json:"submit_time"`
}

type aiTrainingWorkflowsResponse struct {
	TrainingWorkflows []aiTrainingWorkflow `json:"training_workflows"`
	NextPageToken     string               `json:"next_page_token"`
}

// The index is an optimization with a Jobs-scan fallback, so a slow or hung
// index page should fail fast rather than ride the SDK defaults (a 60s request
// timeout retried for up to 5 minutes). These bound each page request.
const (
	aiTrainingIndexRequestTimeout = 15 * time.Second
	aiTrainingIndexRetryTimeout   = 15 * time.Second
)

// newAiTrainingIndexClient returns an API client for the index with the shorter
// per-request timeout and retry window. It leaves w.Config untouched.
func newAiTrainingIndexClient(w *databricks.WorkspaceClient) (*client.DatabricksClient, error) {
	clientCfg, err := config.HTTPClientConfigFromConfig(w.Config)
	if err != nil {
		return nil, err
	}
	clientCfg.HTTPTimeout = aiTrainingIndexRequestTimeout
	clientCfg.RetryTimeout = aiTrainingIndexRetryTimeout
	clientCfg.Transport = httptransport.WithoutReadRetries(clientCfg.Transport)
	return client.NewWithClient(w.Config, httpclient.NewApiClient(clientCfg))
}

// listAiTrainingWorkflows pages the index and returns every workflow ref the
// caller owns. Pagination stops at the end or when a page token repeats, which
// guards against a stuck or cycling cursor without an arbitrary page cap.
func listAiTrainingWorkflows(ctx context.Context, w *databricks.WorkspaceClient, activeOnly bool) ([]workflowRef, error) {
	apiClient, err := newAiTrainingIndexClient(w)
	if err != nil {
		return nil, fmt.Errorf("failed to create API client: %w", err)
	}

	var refs []workflowRef
	seenTokens := map[string]bool{}
	// The index can return the same job_run_id on more than one page; dedupe so
	// the newest-`limit` truncation counts unique runs, not repeats.
	seenIDs := map[int64]bool{}
	var pageToken string
	for {
		query := map[string]any{"page_size": aiTrainingWorkflowsPageSize}
		if activeOnly {
			query["active_only"] = true
		}
		if pageToken != "" {
			query["page_token"] = pageToken
		}

		var resp aiTrainingWorkflowsResponse
		err = apiClient.Do(ctx, http.MethodGet, aiTrainingWorkflowsPath, auth.WorkspaceIDHeaders(w.Config), nil, query, &resp)
		if err != nil {
			return nil, fmt.Errorf("failed to list training workflows: %w", err)
		}

		for _, wf := range resp.TrainingWorkflows {
			id, err := wf.JobRunID.Int64()
			if err != nil || id == 0 || seenIDs[id] {
				continue
			}
			seenIDs[id] = true
			refs = append(refs, workflowRef{jobRunID: id, submitTimeMs: parseSubmitTimeMs(wf.SubmitTime)})
		}

		if resp.NextPageToken == "" || seenTokens[resp.NextPageToken] {
			break
		}
		seenTokens[resp.NextPageToken] = true
		pageToken = resp.NextPageToken
	}
	return refs, nil
}

// parseSubmitTimeMs converts a proto Timestamp (RFC3339 string or {seconds, nanos}
// object) to epoch milliseconds, or 0 when absent or unparseable (so it sorts last).
func parseSubmitTimeMs(raw json.RawMessage) int64 {
	if len(raw) == 0 {
		return 0
	}

	var s string
	if json.Unmarshal(raw, &s) == nil {
		if t, err := time.Parse(time.RFC3339, s); err == nil {
			return t.UnixMilli()
		}
		return 0
	}

	var obj struct {
		Seconds int64 `json:"seconds"`
		Nanos   int64 `json:"nanos"`
	}
	if json.Unmarshal(raw, &obj) == nil {
		return obj.Seconds*1000 + obj.Nanos/1_000_000
	}
	return 0
}
