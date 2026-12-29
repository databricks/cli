package testserver

import (
	"cmp"
	"encoding/hex"
	"slices"
	"strconv"
	"strings"
	"time"

	sdktime "github.com/databricks/databricks-sdk-go/common/types/time"
	"github.com/databricks/databricks-sdk-go/service/ml"
)

type issueDetectionRun struct {
	run   ml.IssueDetectionRun
	token string
}

func addIssueHandlers(server *Server) {
	const base = mlflowPath + "experiments/{experiment}/"
	const issue = base + "issues/{issue}"
	const run = base + "issue-detection-runs/{run}"
	server.Handle("POST", base+"issues", mlflowJSON(createIssue))
	server.Handle("GET", issue, mlflowHandler(getIssue))
	server.Handle("DELETE", issue, mlflowHandler(deleteIssue))
	server.Handle("POST", base+"issues:search", mlflowJSON(searchIssues))
	server.Handle("POST", base+"issues:detect", mlflowJSON(detectIssues))
	server.Handle("GET", run, mlflowHandler(getIssueDetectionRun))
	server.Handle("POST", run+"/cancel", mlflowHandler(cancelIssueDetectionRun))
}

func createIssue(req Request, issue ml.Issue) Response {
	s := req.Workspace
	expID := req.Vars["experiment"]
	if s.activeExperiment(expID) == nil {
		return mlflowNotFound("Experiment", expID)
	}
	if issue.Title == "" || issue.Severity == "" {
		return apiError(400, "INVALID_PARAMETER_VALUE", "Missing title or severity.")
	}
	id := req.URL.Query().Get("issue_id")
	if id == "" {
		id = "iss-" + req.Workspace.nextDashboardID()
	} else {
		raw, ok := strings.CutPrefix(id, "iss-")
		_, err := hex.DecodeString(raw)
		if !ok || err != nil || len(raw) != 32 || raw != strings.ToLower(raw) {
			return apiError(400, "INVALID_PARAMETER_VALUE", "Invalid issue_id.")
		}
	}
	issue.IssueId = id
	issue.Name = "experiments/" + expID + "/issues/" + id
	if _, ok := s.issues[issue.Name]; ok {
		return apiError(409, "ALREADY_EXISTS", "Issue already exists.")
	}
	issue.Status = cmp.Or(issue.Status, ml.IssueStatusPending)
	issue.SourceType = cmp.Or(issue.SourceType, ml.IssueSourceTypeManual)
	issue.CreatedBy = s.CurrentUser().UserName
	issue.LastUpdatedBy = issue.CreatedBy
	issue.CreateTime = sdktime.New(time.UnixMilli(req.nowMilli()))
	issue.UpdateTime = issue.CreateTime
	if issue.LastSeenTime == nil {
		if issue.SourceType != ml.IssueSourceTypeManual {
			return apiError(400, "INVALID_PARAMETER_VALUE", "Missing last_seen_time.")
		}
		issue.LastSeenTime = issue.CreateTime
	}
	s.issues[issue.Name] = issue
	return Response{Body: issue}
}

func getIssue(req Request) Response {
	name := strings.TrimPrefix(req.URL.Path, mlflowPath)
	issue, ok := req.Workspace.issues[name]
	if !ok {
		return mlflowNotFound("Issue", name)
	}
	return Response{Body: issue}
}

func deleteIssue(req Request) Response {
	name := strings.TrimPrefix(req.URL.Path, mlflowPath)
	if _, ok := req.Workspace.issues[name]; !ok {
		return mlflowNotFound("Issue", name)
	}
	delete(req.Workspace.issues, name)
	return Response{}
}

func searchIssues(req Request, body ml.SearchIssuesRequest) Response {
	expID := req.Vars["experiment"]
	if req.Workspace.activeExperiment(expID) == nil {
		return mlflowNotFound("Experiment", expID)
	}
	if len(body.Categories) > 0 || len(body.TagFilters) > 0 {
		return apiError(400, "INVALID_PARAMETER_VALUE",
			"Category and tag filters are unsupported by the test server.")
	}
	prefix := "experiments/" + expID + "/issues/"
	issues := listChildren(req.Workspace.issues, prefix)
	query := strings.ToLower(body.Query)
	issues = slices.DeleteFunc(issues, func(issue ml.Issue) bool {
		return !strings.Contains(strings.ToLower(issue.Title), query) ||
			len(body.Statuses) > 0 && !slices.Contains(body.Statuses, issue.Status) ||
			len(body.Severities) > 0 && !slices.Contains(body.Severities, issue.Severity)
	})
	statuses := []ml.IssueStatus{
		ml.IssueStatusPending, ml.IssueStatusResolved, ml.IssueStatusRejected,
	}
	severities := []ml.IssueSeverity{
		ml.IssueSeverityLow, ml.IssueSeverityMedium, ml.IssueSeverityHigh,
	}
	// listChildren returns copies in issue ID order. Keep that order for ties.
	slices.SortStableFunc(issues, func(a, b ml.Issue) int {
		// The API groups by status first in both directions (ml.IssueSortKey).
		if a.Status != b.Status {
			return slices.Index(statuses, a.Status) - slices.Index(statuses, b.Status)
		}
		if body.SortOrder != ml.SortOrderAscending {
			a, b = b, a
		}
		switch body.SortKey {
		case ml.IssueSortKeyCreateTime:
			return a.CreateTime.AsTime().Compare(b.CreateTime.AsTime())
		case ml.IssueSortKeyUpdateTime:
			return a.UpdateTime.AsTime().Compare(b.UpdateTime.AsTime())
		case ml.IssueSortKeyLastSeenTime:
			return a.LastSeenTime.AsTime().Compare(b.LastSeenTime.AsTime())
		default:
			return cmp.Or(
				slices.Index(severities, a.Severity)-slices.Index(severities, b.Severity),
				a.LastSeenTime.AsTime().Compare(b.LastSeenTime.AsTime()),
			)
		}
	})
	size := min(cmp.Or(body.PageSize, 20), 100)
	page, token, invalid := pageFromToken(issues, size, body.PageToken)
	if invalid != nil {
		return *invalid
	}
	if body.View != ml.IssueViewFull {
		for i := range page {
			page[i].Description = ""
			// Decoding the create request puts Description in ForceSendFields.
			// Leaving it there would send an empty string in BASIC results.
			fields := page[i].ForceSendFields
			if j := slices.Index(fields, "Description"); j >= 0 {
				page[i].ForceSendFields = slices.Concat(fields[:j], fields[j+1:])
			}
		}
	}
	return Response{Body: ml.SearchIssuesResponse{
		Issues: page, TotalSize: len(issues), NextPageToken: token,
	}}
}

func detectIssues(req Request, body ml.DetectIssuesRequest) Response {
	s := req.Workspace
	expID := req.Vars["experiment"]
	if s.activeExperiment(expID) == nil {
		return mlflowNotFound("Experiment", expID)
	}
	if len(body.TraceIds) > 0 && body.FilterString != "" {
		return apiError(400, "INVALID_PARAMETER_VALUE",
			"Cannot specify both trace_ids and filter_string.")
	}
	prefix := "experiments/" + expID + "/issue-detection-runs/"
	if body.IdempotencyToken != "" {
		for _, prior := range listChildren(s.issueDetectionRuns, prefix) {
			if prior.token == body.IdempotencyToken {
				return Response{Body: ml.DetectIssuesResponse{
					IssueDetectionRun: &prior.run,
				}}
			}
		}
	}
	id := strconv.FormatInt(req.Workspace.nextID(), 10)
	run := ml.IssueDetectionRun{
		Name:      prefix + id,
		JobRunId:  id,
		StartTime: sdktime.New(time.UnixMilli(req.nowMilli())),
		State:     ml.IssueDetectionRunStateIssueDetectionRunStateRunning,
	}
	s.issueDetectionRuns[run.Name] = &issueDetectionRun{
		run: run, token: body.IdempotencyToken,
	}
	return Response{Body: ml.DetectIssuesResponse{IssueDetectionRun: &run}}
}

func getIssueDetectionRun(req Request) Response {
	name := strings.TrimPrefix(req.URL.Path, mlflowPath)
	detection := req.Workspace.issueDetectionRuns[name]
	if detection == nil {
		return mlflowNotFound("Issue detection run", name)
	}
	return Response{Body: detection.run}
}

func cancelIssueDetectionRun(req Request) Response {
	name := strings.TrimSuffix(strings.TrimPrefix(req.URL.Path, mlflowPath), "/cancel")
	detection := req.Workspace.issueDetectionRuns[name]
	if detection == nil {
		return mlflowNotFound("Issue detection run", name)
	}
	run := &detection.run
	if run.EndTime == nil {
		run.State = ml.IssueDetectionRunStateIssueDetectionRunStateCanceled
		run.EndTime = sdktime.New(time.UnixMilli(req.nowMilli()))
	}
	return Response{Body: ml.CancelIssueDetectionRunResponse{IssueDetectionRun: run}}
}
