package clusters

import (
	"bytes"
	"encoding/json"
	"fmt"
	"iter"
	"net/url"
	"strings"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/sdkgo"
	clusters "github.com/databricks/sdk-go/clusters/v2"
	"github.com/spf13/cobra"
)

func listModularOverride(cmd *cobra.Command, req *clusters.ListClustersRequest) {
	cmd.Annotations["headerTemplate"] = cmdio.Heredoc(`
	{{header "ID"}}	{{header "Name"}}	{{header "State"}}`)
	cmd.Annotations["template"] = cmdio.Heredoc(`
	{{range .}}{{.ClusterId | green}}	{{.ClusterName | cyan}}	` +
		`{{if eq .State "RUNNING"}}{{green "%s" .State}}` +
		`{{else if eq .State "TERMINATED"}}{{red "%s" .State}}` +
		`{{else}}{{blue "%s" .State}}{{end}}
	{{end}}`)

	fs := cmd.Flags()
	pinned := fs.Bool("is-pinned", false, "Filter clusters by pinned status")
	policy := fs.String("policy-id", "", "Filter clusters by policy id")
	var sources, states listFilter
	fs.Var(&sources, "cluster-sources", "Filter clusters by source")
	fs.Var(&states, "cluster-states", "Filter clusters by states")

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, clusters.NewClient)
		if err != nil {
			return err
		}
		limit, err := fs.GetInt("limit")
		if err != nil {
			return err
		}
		if limit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", limit)
		}
		if limit > 0 {
			ctx = cmdio.WithLimit(ctx, limit)
		}

		// ListClustersRequest only models pagination. The classic SDK omits
		// zero-valued filters and repeats each list key in input order.
		query := url.Values{}
		if len(sources) > 0 {
			query["filter_by.cluster_sources"] = sources
		}
		if len(states) > 0 {
			query["filter_by.cluster_states"] = states
		}
		if *pinned {
			query.Set("filter_by.is_pinned", "true")
		}
		if *policy != "" {
			query.Set("filter_by.policy_id", *policy)
		}
		var page *json.RawMessage
		if root.OutputType(cmd) == flags.OutputJSON {
			page = new(json.RawMessage)
		}
		pageCtx := sdkgo.WithListFields(sdkgo.WithPaginationUserAgent(ctx), query, page)
		items := c.ListClustersIter(pageCtx, *req)
		return cmdio.RenderSeq(ctx, clusterRows(items, page))
	}
}

type listFilter []string

func (f *listFilter) Set(value string) error {
	*f = append(*f, strings.Split(value, ",")...)
	return nil
}

func (f *listFilter) String() string {
	return strings.Join(*f, ",")
}

func (f *listFilter) Type() string {
	return "[]string"
}

func clusterRows(
	items iter.Seq2[*clusters.ClusterInfo, error],
	rawPage *json.RawMessage,
) iter.Seq2[any, error] {
	return func(yield func(any, error) bool) {
		var page struct {
			Clusters []struct {
				Source *string `json:"cluster_source"`
			} `json:"clusters"`
		}
		for item, err := range items {
			if err != nil {
				yield(nil, err)
				return
			}
			if rawPage == nil {
				// The text template expects empty strings for missing fields.
				if item.ClusterId == nil {
					item.ClusterId = new(string)
				}
				if item.ClusterName == nil {
					item.ClusterName = new(string)
				}
				if !yield(item, nil) {
					return
				}
				continue
			}

			// ClusterInfo lacks cluster_source. Read it once per page in
			// iterator order, even when a cluster has no ID or source.
			if len(page.Clusters) == 0 {
				if err := json.Unmarshal(*rawPage, &page); err != nil {
					yield(nil, err)
					return
				}
			}
			row, err := clusterJSON(item, page.Clusters[0].Source)
			if !yield(row, err) || err != nil {
				return
			}
			page.Clusters = page.Clusters[1:]
		}
	}
}

func clusterJSON(item *clusters.ClusterInfo, source *string) (map[string]any, error) {
	b, err := item.MarshalJSON()
	if err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(b))
	decoder.UseNumber()
	var row map[string]any
	if err := decoder.Decode(&row); err != nil {
		return nil, err
	}
	if source != nil {
		row["cluster_source"] = *source
	}
	return row, nil
}

func init() {
	listModularOverrides = append(listModularOverrides, listModularOverride)
}
