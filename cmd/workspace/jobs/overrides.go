package jobs

import (
	"context"
	"errors"
	"fmt"

	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/sdkgo"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	jobsv2 "github.com/databricks/sdk-go/jobs/v2"
	"github.com/spf13/cobra"
)

func listOverride(listCmd *cobra.Command, listReq *jobs.ListJobsRequest) {
	listCmd.Annotations["template"] = cmdio.Heredoc(`
	{{range .}}{{green "%d" .JobId}}	{{.Settings.Name}}
	{{end}}`)
}

func listModularOverride(listCmd *cobra.Command, req *jobsv2.ListJobsRequest) {
	listCmd.Annotations["template"] = cmdio.Heredoc(`
	{{range .}}{{green "%d" (value .JobId)}}	{{value .Settings.Name}}
	{{end}}`)

	// ListJobsIter pages through jobs, but only the classic SDK also pages
	// through each expanded job's settings.
	run := listCmd.RunE
	listCmd.RunE = func(cmd *cobra.Command, args []string) error {
		if req.ExpandTasks == nil || !*req.ExpandTasks {
			return run(cmd, args)
		}
		limit, err := cmd.Flags().GetInt("limit")
		if err != nil {
			return err
		}
		if limit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", limit)
		}
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		client, err := sdkgo.NewClient(ctx, w.Config, jobsv2.NewClient)
		if err != nil {
			return err
		}

		items := client.ListJobsIter(sdkgo.WithPaginationUserAgent(ctx), *req)
		expanded := func(yield func(*jobsv2.BaseJob, error) bool) {
			count := 0
			for job, err := range items {
				// RenderSeq looks ahead one item. Avoid fetching its settings.
				if limit > 0 && count == limit {
					return
				}
				if err == nil && job.HasMore != nil && *job.HasMore {
					err = expandJob(ctx, client, job)
				}
				if !yield(job, err) || err != nil {
					return
				}
				count++
			}
		}
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), expanded)
	}
}

// Like the classic Jobs.List, keep the list metadata but replace the four
// paged arrays with the complete ones from jobs/get, starting at page one.
func expandJob(ctx context.Context, client *jobsv2.Client, job *jobsv2.BaseJob) error {
	if job.JobId == nil || job.Settings == nil {
		return errors.New("cannot expand a job without job_id and settings")
	}
	req := jobsv2.GetJobRequest{JobId: job.JobId}
	var all jobsv2.JobSettings
	for {
		page, err := client.GetJob(ctx, req)
		if err != nil {
			return err
		}
		settings := page.Settings
		if settings == nil {
			return fmt.Errorf("cannot expand job %d without settings", *job.JobId)
		}
		all.Tasks = append(all.Tasks, settings.Tasks...)
		all.JobClusters = append(all.JobClusters, settings.JobClusters...)
		all.Parameters = append(all.Parameters, settings.Parameters...)
		all.Environments = append(all.Environments, settings.Environments...)
		req.PageToken = page.NextPageToken
		if req.PageToken == nil || *req.PageToken == "" {
			break
		}
	}
	job.Settings.Tasks = all.Tasks
	job.Settings.JobClusters = all.JobClusters
	job.Settings.Parameters = all.Parameters
	job.Settings.Environments = all.Environments
	job.HasMore = new(false)
	return nil
}

func listRunsOverride(listRunsCmd *cobra.Command, listRunsReq *jobs.ListRunsRequest) {
	listRunsCmd.Annotations["headerTemplate"] = cmdio.Heredoc(`
	{{header "Job ID"}}	{{header "Run ID"}}	{{header "Result State"}}	URL`)
	listRunsCmd.Annotations["template"] = cmdio.Heredoc(`
	{{range .}}{{green "%d" .JobId}}	{{cyan "%d" .RunId}}	{{if eq .State.ResultState "SUCCESS"}}{{"SUCCESS"|green}}{{else}}{{red "%s" .State.ResultState}}{{end}}	{{.RunPageUrl}}
	{{end}}`)
}

func listRunsModularOverride(cmd *cobra.Command, _ *jobsv2.ListRunsRequest) {
	// Reuse the header. Only the modular rows read a missing state as an empty result.
	listRunsOverride(cmd, nil)
	cmd.Annotations["template"] = cmdio.Heredoc(`
	{{range . -}}
	{{$result := value (value .State).ResultState -}}
	{{green "%d" (value .JobId)}}	{{cyan "%d" (value .RunId)}}	{{if eq $result "SUCCESS" -}}
	{{green "SUCCESS"}}{{else}}{{red "%s" $result}}{{end}}	{{value .RunPageUrl}}
	{{end}}`)
}

func init() {
	listOverrides = append(listOverrides, listOverride)
	listModularOverrides = append(listModularOverrides, listModularOverride)
	listRunsOverrides = append(listRunsOverrides, listRunsOverride)
	listRunsModularOverrides = append(listRunsModularOverrides, listRunsModularOverride)
}
