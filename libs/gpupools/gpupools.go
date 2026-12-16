// Package gpupools reads a workspace's GPU Pools, which the API still calls provisioned capacities.
package gpupools

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/client"
)

const apiPath = "/api/2.0/ai-training/provisioned-capacities"

// listPageSize is the per-request page size for the list endpoint. A workspace holds very few
// pools, so this is effectively a single page.
const listPageSize = 100

// listMaxPages caps pagination so a misbehaving next_page_token can't loop forever.
const listMaxPages = 50

// apiInt64 decodes an int64 that the REST gateway may send either as a JSON number or, per
// proto3 JSON, as a quoted string.
type apiInt64 int64

func (n *apiInt64) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if s == "" || s == "null" {
		return nil
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return err
	}
	*n = apiInt64(v)
	return nil
}

// Pool mirrors the ProvisionedCapacity proto's JSON, the wire form of a GPU Pool.
type Pool struct {
	Name   string  `json:"name"`
	Spec   *Spec   `json:"spec"`
	Status *Status `json:"status"`
}

type Spec struct {
	AcceleratorType  string   `json:"accelerator_type"`
	AcceleratorCount apiInt64 `json:"accelerator_count"`
}

type Status struct {
	Usage *Usage `json:"usage"`
}

type Usage struct {
	UsedAcceleratorCount apiInt64 `json:"used_accelerator_count"`
	IdleAcceleratorCount apiInt64 `json:"idle_accelerator_count"`
}

type listResponse struct {
	ProvisionedCapacities []Pool `json:"provisioned_capacities"`
	NextPageToken         string `json:"next_page_token"`
}

// List returns every GPU Pool of the workspace. Usage is absent from list responses.
func List(ctx context.Context, w *databricks.WorkspaceClient) ([]Pool, error) {
	apiClient, err := client.New(w.Config)
	if err != nil {
		return nil, fmt.Errorf("failed to create API client: %w", err)
	}

	var out []Pool
	pageToken := ""
	for range listMaxPages {
		// GET query params ride the request arg (the SDK serializes them for a GET), matching the
		// sibling workflows call.
		query := map[string]any{"page_size": listPageSize}
		if pageToken != "" {
			query["page_token"] = pageToken
		}
		var resp listResponse
		// WorkspaceIDHeaders is required so unified hosts route the call to the caller's
		// workspace rather than relying on Config.WorkspaceID alone.
		if err := apiClient.Do(ctx, http.MethodGet, apiPath, auth.WorkspaceIDHeaders(w.Config), nil, query, &resp); err != nil {
			return nil, err
		}
		out = append(out, resp.ProvisionedCapacities...)
		if resp.NextPageToken == "" {
			break
		}
		pageToken = resp.NextPageToken
	}
	return out, nil
}

// Get returns one GPU Pool by its bare ID, including its usage summary.
func Get(ctx context.Context, w *databricks.WorkspaceClient, id string) (*Pool, error) {
	apiClient, err := client.New(w.Config)
	if err != nil {
		return nil, fmt.Errorf("failed to create API client: %w", err)
	}
	var pool Pool
	// PathEscape the id: it is user-supplied, so a stray "/" or "?" would otherwise be parsed as
	// extra path segments or a query string rather than staying part of the resource id.
	//
	// WorkspaceIDHeaders is required so unified hosts route the call to the caller's workspace
	// rather than relying on Config.WorkspaceID alone.
	if err := apiClient.Do(ctx, http.MethodGet, apiPath+"/"+url.PathEscape(id), auth.WorkspaceIDHeaders(w.Config), nil, nil, &pool); err != nil {
		return nil, err
	}
	return &pool, nil
}
