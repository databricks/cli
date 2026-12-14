package pipelines

import (
	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/databricks-sdk-go/service/pipelines"
	"github.com/spf13/cobra"
)

type datasetsResult struct {
	PipelineId string `json:"pipeline_id"`
	UpdateId   string `json:"update_id"`
	// Newer updates without a graph that were skipped to reach UpdateId.
	SkippedUpdates []string      `json:"skipped_updates,omitempty"`
	Datasets       []datasetInfo `json:"datasets"`
}

type datasetInfo struct {
	Name        string                `json:"name"`
	Kind        string                `json:"kind"`
	DatasetType pipelines.DatasetType `json:"dataset_type,omitempty"`
	// A pointer so that JSON has is_private for every dataset and for no sink.
	IsPrivate *bool  `json:"is_private,omitempty"`
	Format    string `json:"format,omitempty"`
	// Datasets of the pipeline read by the flows that write this one.
	Inputs []string `json:"inputs"`

	// Text output only.
	Type    string `json:"-"`
	Private string `json:"-"`
}

const datasetsTemplate = `Datasets of pipeline {{.PipelineId}} in update {{.UpdateId}}:
{{if .Datasets}}{{header "Name"}}	{{header "Type"}}	{{header "Private"}}	{{header "Reads from"}}
{{range .Datasets}}{{.Name}}	{{.Type}}	{{.Private}}	{{if .Inputs}}{{join .Inputs ", "}}{{else}}-{{end}}
{{end}}{{else}}No datasets found.
{{end}}`

func newDatasetsResult(g *pipelineGraph) datasetsResult {
	result := datasetsResult{
		PipelineId:     g.PipelineId,
		UpdateId:       g.UpdateId,
		SkippedUpdates: g.SkippedUpdates,
		Datasets:       make([]datasetInfo, 0, len(g.Nodes)),
	}
	for _, n := range g.Nodes {
		info := datasetInfo{
			Name:   n.Name,
			Kind:   n.Kind,
			Format: n.Format,
			Inputs: n.inputNames(),
			Type:   n.displayType(),
			// Only datasets can be private.
			Private: "-",
		}
		if info.Inputs == nil {
			info.Inputs = []string{}
		}
		if n.Kind == nodeKindDataset {
			info.DatasetType = n.DatasetType
			info.IsPrivate = &n.IsPrivate
			info.Private = "no"
			if n.IsPrivate {
				info.Private = "yes"
			}
		}
		result.Datasets = append(result.Datasets, info)
	}
	return result
}

func datasetsCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "datasets [flags] [KEY|PIPELINE_ID]",
		Args:  root.MaximumNArgs(1),
		Short: "*Private Preview* List the datasets and sinks of a pipeline",
		Long: graphPreviewNotice + `

List the datasets and sinks of a pipeline identified by KEY, the unique name of
the pipeline as defined in its YAML file, or by PIPELINE_ID, the unique
identifier of the pipeline. Show the type of each, whether it is private, and
the datasets of the pipeline it reads from.

` + graphUpdateHelp,
		Example: `  # List the datasets of the pipeline my_pipeline
  databricks pipelines datasets my_pipeline

  # List them as JSON, from the most recent update that is not a dry run
  databricks pipelines datasets my_pipeline --last-run --output json`,
	}

	var updateFlags graphUpdateFlags
	updateFlags.register(cmd)

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		if err := updateFlags.validate(cmd); err != nil {
			return err
		}
		_, pipelineId, w, err := resolvePipeline(cmd, args, nil)
		if err != nil {
			return err
		}
		ctx := cmd.Context()

		g, err := fetchPipelineGraph(ctx, w, pipelineId, updateFlags)
		if err != nil {
			return err
		}
		return cmdio.RenderWithTemplate(ctx, newDatasetsResult(g), "", datasetsTemplate)
	}

	return cmd
}
