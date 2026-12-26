package pipelines

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/workspaceurls"
	"github.com/databricks/databricks-sdk-go/service/pipelines"
	"github.com/spf13/cobra"
)

// describeRecentUpdates is how many updates pipelines describe lists.
const describeRecentUpdates = 5

// describeSourcesShown is how many source paths the text output lists.
const describeSourcesShown = 10

type describeResult struct {
	Pipeline      describePipeline `json:"pipeline"`
	RecentUpdates []describeUpdate `json:"recent_updates"`
}

type describeUpdate struct {
	UpdateId     string `json:"update_id"`
	State        string `json:"state,omitempty"`
	CreationTime string `json:"creation_time,omitempty"`
}

type describePipeline struct {
	Name       string `json:"name,omitempty"`
	PipelineId string `json:"pipeline_id"`
	State      string `json:"state,omitempty"`
	Health     string `json:"health,omitempty"`
	URL        string `json:"url"`
	Catalog    string `json:"catalog,omitempty"`
	Schema     string `json:"schema,omitempty"`
	RootPath   string `json:"root_path,omitempty"`
	// Notebook, file and glob paths; JAR, Maven and wheel libraries are not
	// source code.
	Sources      []string `json:"sources,omitempty"`
	Serverless   bool     `json:"serverless"`
	Channel      string   `json:"channel,omitempty"`
	Edition      string   `json:"edition,omitempty"`
	RunAs        string   `json:"run_as,omitempty"`
	Creator      string   `json:"creator,omitempty"`
	LastModified string   `json:"last_modified,omitempty"`
}

// describeText is what the text template renders.
type describeText struct {
	Pipeline    describePipeline
	PublishesTo string
	Sources     []string
	Updates     []describeUpdate
}

const describeTemplate = `{{with .Pipeline}}{{if .Name}}Name:	{{.Name}}
{{end}}ID:	{{.PipelineId}}
{{if .State}}State:	{{.State}}
{{end}}{{if .Health}}Health:	{{.Health}}
{{end}}URL:	{{.URL}}
{{end}}{{if .PublishesTo}}Publishes to:	{{.PublishesTo}}
{{end}}{{with .Pipeline}}{{if .RootPath}}Root path:	{{.RootPath}}
{{end}}{{end}}{{range $i, $source := .Sources}}{{if eq $i 0}}Source code:{{end}}	{{$source}}
{{end}}{{with .Pipeline}}Serverless:	{{if .Serverless}}yes{{else}}no{{end}}
{{if .Channel}}Channel:	{{.Channel}}
{{end}}{{if .Edition}}Edition:	{{.Edition}}
{{end}}{{if .RunAs}}Run as:	{{.RunAs}}
{{end}}{{if .Creator}}Creator:	{{.Creator}}
{{end}}{{if .LastModified}}Last modified:	{{.LastModified}}
{{end}}{{end}}
Recent updates:
{{if .Updates}}{{header "Update ID"}}	{{header "State"}}	{{header "Started"}}
{{range .Updates}}{{.UpdateId}}	{{.State}}	{{.CreationTime}}
{{end}}{{else}}No updates found.
{{end}}`

// describePublishesTo is where the pipeline publishes, as catalog.schema.
func describePublishesTo(p describePipeline) string {
	if p.Catalog != "" && p.Schema != "" {
		return p.Catalog + "." + p.Schema
	}
	return p.Catalog + p.Schema
}

func newDescribePipeline(p *pipelines.GetPipelineResponse) describePipeline {
	result := describePipeline{
		Name:       p.Name,
		PipelineId: p.PipelineId,
		State:      string(p.State),
		Health:     string(p.Health),
		Creator:    p.CreatorUserName,
		RunAs:      p.RunAsUserName,
	}
	if p.LastModified != 0 {
		result.LastModified = time.UnixMilli(p.LastModified).UTC().Format(time.RFC3339)
	}
	if result.RunAs == "" && p.RunAs != nil {
		result.RunAs = p.RunAs.ServicePrincipalName
		if result.RunAs == "" {
			result.RunAs = p.RunAs.UserName
		}
		if result.RunAs == "" {
			result.RunAs = p.RunAs.GroupName
		}
	}
	if spec := p.Spec; spec != nil {
		result.Catalog, result.Schema = spec.Catalog, spec.Schema
		// Pipelines that publish to the Hive metastore name the schema target.
		if result.Schema == "" {
			result.Schema = spec.Target
		}
		result.RootPath = spec.RootPath
		for _, l := range spec.Libraries {
			switch {
			case l.Notebook != nil:
				result.Sources = append(result.Sources, l.Notebook.Path)
			case l.File != nil:
				result.Sources = append(result.Sources, l.File.Path)
			case l.Glob != nil:
				result.Sources = append(result.Sources, l.Glob.Include)
			}
		}
		result.Serverless = spec.Serverless
		result.Channel = spec.Channel
		// Edition is hidden for serverless pipelines: they always run as
		// ADVANCED, whatever edition says.
		if !spec.Serverless {
			result.Edition = spec.Edition
		}
	}
	return result
}

func fetchDescribeResult(ctx context.Context, target pipelineTarget) (describeResult, error) {
	w, pipelineId := target.Client, target.ID
	p, err := w.Pipelines.Get(ctx, pipelines.GetPipelineRequest{PipelineId: pipelineId})
	if err != nil {
		return describeResult{}, err
	}
	updates := make([]describeUpdate, 0, describeRecentUpdates)
	// Not fetchPipelineUpdates: it reads every page, and describe needs only
	// the first few updates that are not validation runs.
	request := pipelines.ListUpdatesRequest{PipelineId: pipelineId}
	for {
		resp, err := w.Pipelines.ListUpdates(ctx, request)
		if err != nil {
			return describeResult{}, fmt.Errorf("failed to list updates of pipeline %s: %w", pipelineId, err)
		}
		for _, u := range resp.Updates {
			if len(updates) == describeRecentUpdates {
				break
			}
			if !u.ValidateOnly {
				updates = append(updates, describeUpdate{
					UpdateId:     u.UpdateId,
					State:        string(u.State),
					CreationTime: time.UnixMilli(u.CreationTime).UTC().Format(time.RFC3339),
				})
			}
		}
		if len(updates) == describeRecentUpdates || resp.NextPageToken == "" {
			break
		}
		request.PageToken = resp.NextPageToken
	}
	pipeline := newDescribePipeline(p)
	pipeline.URL = target.URL
	// A PIPELINE_ID has no bundle, so no URL from it.
	if pipeline.URL == "" {
		workspaceID, err := auth.ResolveWorkspaceID(ctx, w)
		if err != nil {
			// The ID only adds ?w= to the URL, so describe goes on without it.
			log.Warnf(ctx, "Could not determine workspace ID: %v", err)
		}
		pipeline.URL, err = workspaceurls.NewResolver(nil).BuildResourceURL(ctx, w.Config.Host, "pipelines", pipelineId, workspaceID)
		if err != nil {
			return describeResult{}, err
		}
	}
	return describeResult{Pipeline: pipeline, RecentUpdates: updates}, nil
}

// describeSources returns the source paths the text output lists, with a
// last line that counts the rest.
func describeSources(sources []string) []string {
	if len(sources) <= describeSourcesShown {
		return sources
	}
	shown := slices.Clone(sources[:describeSourcesShown])
	return append(shown, fmt.Sprintf("… and %d more", len(sources)-describeSourcesShown))
}

func describeCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "describe [flags] [KEY|PIPELINE_ID]",
		Args:  root.MaximumNArgs(1),
		Short: "Summarize a pipeline",
		Long: `Summarize a pipeline identified by KEY, the unique name of the pipeline as
defined in its YAML file, or by PIPELINE_ID, the unique identifier of the
pipeline: its settings, where its source code is, a link to it in the
workspace, and its 5 most recent updates.`,
		Example: `  # Summarize the pipeline my_pipeline
  databricks pipelines describe my_pipeline

  # Summarize a pipeline by its ID, as JSON
  databricks pipelines describe 3fb8e5a1-0d2c-4a6b-9f1e-2c7d8e9f0a1b --output json`,
	}

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		target, err := resolvePipelineTarget(cmd, args)
		if err != nil {
			return err
		}
		ctx := cmd.Context()

		result, err := fetchDescribeResult(ctx, target)
		if err != nil {
			return err
		}

		if root.OutputType(cmd) != flags.OutputText {
			return cmdio.Render(ctx, result)
		}
		text := describeText{
			Pipeline:    result.Pipeline,
			PublishesTo: describePublishesTo(result.Pipeline),
			Sources:     describeSources(result.Pipeline.Sources),
			Updates:     result.RecentUpdates,
		}
		return cmdio.RenderWithTemplate(ctx, text, "", describeTemplate)
	}

	return cmd
}
