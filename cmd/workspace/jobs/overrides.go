package jobs

import (
	"context"
	"errors"
	"fmt"
	"iter"

	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/sdkgo"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	jobsv2 "github.com/databricks/sdk-go/jobs/v2"
	"github.com/databricks/sdk-go/options/call"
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

	run := listCmd.RunE
	listCmd.RunE = func(cmd *cobra.Command, args []string) error {
		if req.ExpandTasks == nil || !*req.ExpandTasks {
			return run(cmd, args)
		}
		return renderExpandedList(cmd, *req, (*jobsv2.Client).ListJobsIter, expandJob)
	}
}

// The generated --limit caps the total results, while req.Limit is the page size.
func renderExpandedList[R, T any](
	cmd *cobra.Command,
	req R,
	list func(*jobsv2.Client, context.Context, R, ...call.Option) iter.Seq2[*T, error],
	expand func(context.Context, *jobsv2.Client, *T) error,
) error {
	ctx := cmd.Context()
	w := cmdctx.WorkspaceClient(ctx)
	client, err := sdkgo.NewClient(ctx, w.Config, jobsv2.NewClient)
	if err != nil {
		return err
	}
	limit, err := cmd.Flags().GetInt("limit")
	if err != nil {
		return err
	}
	if limit < 0 {
		return fmt.Errorf("--limit must be a non-negative integer, got %d", limit)
	}
	if limit > 0 {
		ctx = cmdio.WithLimit(ctx, limit)
	}
	items := list(client, sdkgo.WithPaginationUserAgent(ctx), req)
	expanded := withExpandedTasks(ctx, client, items, limit, expand)
	return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), expanded)
}

// The SDK iterators page through jobs or runs but leave each item's arrays
// on the first page. Expand after filtering and before rendering the item.
func withExpandedTasks[T any](
	ctx context.Context,
	client *jobsv2.Client,
	items iter.Seq2[*T, error],
	limit int,
	expand func(context.Context, *jobsv2.Client, *T) error,
) iter.Seq2[*T, error] {
	return func(yield func(*T, error) bool) {
		count := 0
		for item, err := range items {
			// RenderSeq looks ahead one item. Avoid fetching its details.
			if limit > 0 && count == limit {
				return
			}
			if err == nil {
				err = expand(ctx, client, item)
			}
			if !yield(item, err) || err != nil {
				return
			}
			count++
		}
	}
}

// Like the classic Jobs.List, keep the list metadata but replace the four
// paged arrays with the complete ones from jobs/get, starting at page one.
func expandJob(ctx context.Context, client *jobsv2.Client, job *jobsv2.BaseJob) error {
	if job.HasMore == nil || !*job.HasMore {
		return nil
	}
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

// Like the classic Jobs.ListRuns, replace only the four arrays from runs/get.
// Its first page overlaps the list response, so start with empty arrays.
func expandRun(ctx context.Context, client *jobsv2.Client, run *jobsv2.BaseRun) error {
	if run.HasMore == nil || !*run.HasMore {
		return nil
	}
	if run.RunId == nil {
		return errors.New("cannot expand a run without run_id")
	}
	req := jobsv2.GetRunRequest{RunId: run.RunId}
	var all jobsv2.BaseRun
	for {
		page, err := client.GetRun(ctx, req)
		if err != nil {
			return err
		}
		all.Tasks = append(all.Tasks, page.Tasks...)
		all.JobClusters = append(all.JobClusters, page.JobClusters...)
		all.JobParameters = append(all.JobParameters, page.JobParameters...)
		all.RepairHistory = append(all.RepairHistory, page.RepairHistory...)
		req.PageToken = page.NextPageToken
		if req.PageToken == nil || *req.PageToken == "" {
			break
		}
	}
	run.Tasks = all.Tasks
	run.JobClusters = all.JobClusters
	run.JobParameters = all.JobParameters
	run.RepairHistory = all.RepairHistory
	run.HasMore = new(false)
	return nil
}

func listRunsOverride(listRunsCmd *cobra.Command, listRunsReq *jobs.ListRunsRequest) {
	listRunsCmd.Annotations["headerTemplate"] = cmdio.Heredoc(`
	{{header "Job ID"}}	{{header "Run ID"}}	{{header "Result State"}}	URL`)
	listRunsCmd.Annotations["template"] = cmdio.Heredoc(`
	{{range .}}{{green "%d" .JobId}}	{{cyan "%d" .RunId}}	{{if eq .State.ResultState "SUCCESS"}}{{"SUCCESS"|green}}{{else}}{{red "%s" .State.ResultState}}{{end}}	{{.RunPageUrl}}
	{{end}}`)
}

func listRunsModularOverride(cmd *cobra.Command, req *jobsv2.ListRunsRequest) {
	// Reuse the header. Only the modular rows read a missing state as an empty result.
	listRunsOverride(cmd, nil)
	cmd.Annotations["template"] = cmdio.Heredoc(`
	{{range . -}}
	{{$result := value (value .State).ResultState -}}
	{{green "%d" (value .JobId)}}	{{cyan "%d" (value .RunId)}}	{{if eq $result "SUCCESS" -}}
	{{green "SUCCESS"}}{{else}}{{red "%s" $result}}{{end}}	{{value .RunPageUrl}}
	{{end}}`)

	run := cmd.RunE
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		if req.ExpandTasks == nil || !*req.ExpandTasks {
			return run(cmd, args)
		}

		// The generated RunE binds the oneof after parsing the flags. The
		// expanded path bypasses RunE, so it must bind the two filters here.
		active, err := cmd.Flags().GetBool("active-only")
		if err != nil {
			return err
		}
		completed, err := cmd.Flags().GetBool("completed-only")
		if err != nil {
			return err
		}
		request := *req
		switch {
		case active && completed:
			return errors.New("--active-only and --completed-only cannot both be true")
		case active:
			request.StateConstraint = &jobsv2.ListRunsRequest_StateConstraint_ActiveOnly{
				ActiveOnly: true,
			}
		case completed:
			request.StateConstraint = &jobsv2.ListRunsRequest_StateConstraint_CompletedOnly{
				CompletedOnly: true,
			}
		}
		return renderExpandedList(cmd, request, (*jobsv2.Client).ListRunsIter, expandRun)
	}
}

func init() {
	listOverrides = append(listOverrides, listOverride)
	listModularOverrides = append(listModularOverrides, listModularOverride)
	listRunsOverrides = append(listRunsOverrides, listRunsOverride)
	listRunsModularOverrides = append(listRunsModularOverrides, listRunsModularOverride)
}
