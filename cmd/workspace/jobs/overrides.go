package jobs

import (
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	jobsv2 "github.com/databricks/sdk-go/jobs/v2"
	"github.com/spf13/cobra"
)

func listOverride(listCmd *cobra.Command, listReq *jobs.ListJobsRequest) {
	listCmd.Annotations["template"] = cmdio.Heredoc(`
	{{range .}}{{green "%d" .JobId}}	{{.Settings.Name}}
	{{end}}`)
}

func listRunsOverride(listRunsCmd *cobra.Command, listRunsReq *jobs.ListRunsRequest) {
	listRunsCmd.Annotations["headerTemplate"] = cmdio.Heredoc(`
	{{header "Job ID"}}	{{header "Run ID"}}	{{header "Result State"}}	URL`)
	listRunsCmd.Annotations["template"] = cmdio.Heredoc(`
	{{range .}}{{green "%d" .JobId}}	{{cyan "%d" .RunId}}	{{if eq .State.ResultState "SUCCESS"}}{{"SUCCESS"|green}}{{else}}{{red "%s" .State.ResultState}}{{end}}	{{.RunPageUrl}}
	{{end}}`)
}

func listRunsModularOverride(cmd *cobra.Command, _ *jobsv2.ListRunsRequest) {
	cmd.Annotations["headerTemplate"] = cmdio.Heredoc(`
	{{header "Job ID"}}	{{header "Run ID"}}	{{header "Result State"}}	URL`)
	cmd.Annotations["template"] = cmdio.Heredoc(`
	{{range . -}}
	{{$result := value (value .State).ResultState -}}
	{{green "%d" (value .JobId)}}	{{cyan "%d" (value .RunId)}}	{{if eq $result "SUCCESS" -}}
	{{green "SUCCESS"}}{{else}}{{red "%s" $result}}{{end}}	{{value .RunPageUrl}}
	{{end}}`)
}

func init() {
	listOverrides = append(listOverrides, listOverride)
	listRunsOverrides = append(listRunsOverrides, listRunsOverride)
	listRunsModularOverrides = append(listRunsModularOverrides, listRunsModularOverride)
}
