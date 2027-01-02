package testserver

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/databricks/cli/libs/patchwheel"
	"github.com/databricks/databricks-sdk-go/service/compute"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/databricks/databricks-sdk-go/service/workspace"
)

const missingJobGitProviderMessage = "git_source.git_provider must be one of: github,gitlab,bitbucketcloud,gitlabenterpriseedition,bitbucketserver,azuredevopsservices,githubenterprise,awscodecommit"

// errNoCodeInWorkspace marks a task there is nothing to execute for, e.g. code
// uploaded as a snapshot zip this server never unpacks. The gap is here, not in
// the job, so the task succeeds.
var errNoCodeInWorkspace = errors.New("task code is not in the workspace")

// taskFailureMessage is what a real workspace reports for a task that failed: a
// generic pointer at the run output, on both the task and the run. Measured on
// serverless against a spark_python_task that raises. The run-level message wraps
// it as "Task <key> failed with message: <this>." with a trailing period.
const taskFailureMessage = "Workload failed, see run output for details"

// taskFailure splits a failed task's output the way jobs/runs/get-output does:
// error carries the exception, error_trace the traceback.
type taskFailure struct {
	message string
	trace   string
}

func (e *taskFailure) Error() string {
	return e.message
}

// newTaskFailure takes the exception from the last line of the task's output,
// where a Python traceback ends, or err if the task wrote nothing.
func newTaskFailure(err error, output string) *taskFailure {
	trimmed := strings.TrimRight(output, "\r\n")
	lastLine := strings.TrimSpace(trimmed[strings.LastIndex(trimmed, "\n")+1:])
	return &taskFailure{message: cmp.Or(lastLine, err.Error()), trace: trimmed}
}

// venvPython returns the path to the Python executable in a venv.
// On Unix: venv/bin/python
// On Windows: venv\Scripts\python.exe
func venvPython(venvDir string) string {
	if runtime.GOOS == "windows" {
		return filepath.Join(venvDir, "Scripts", "python.exe")
	}
	return filepath.Join(venvDir, "bin", "python")
}

// validateJobGitSource mirrors Jobs API validation for git_source requests.
func validateJobGitSource(gitSource *jobs.GitSource) *Response {
	if gitSource == nil || gitSource.GitProvider != "" {
		return nil
	}

	response := apiError(400, "INVALID_PARAMETER_VALUE", missingJobGitProviderMessage)
	return &response
}

// validateJobRunAsAndTrigger mirrors the Jobs API rejecting, on create and reset, a run_as with no
// identity and a trigger with no trigger type (pause_status alone is not one), e.g. run_as: {} or
// trigger: {} in the bundle. Update runs it too, which wasn't measured on a workspace.
func validateJobRunAsAndTrigger(runAs *jobs.JobRunAs, trigger *jobs.TriggerSettings) *Response {
	message := ""
	if runAs != nil && runAs.UserName == "" && runAs.ServicePrincipalName == "" && runAs.GroupName == "" {
		message = "run_as object must have user_name or service_principal_name fields filled."
	} else if trigger != nil && !hasTriggerType(*trigger) {
		message = "Missing trigger configuration"
	}
	if message == "" {
		return nil
	}
	resp := apiError(400, "INVALID_PARAMETER_VALUE", message)
	return &resp
}

// hasTriggerType reports whether a trigger sets anything besides pause_status and sql_condition,
// which the SDK documents as used in combination with other trigger types. Verified on the cloud
// only for pause_status alone.
func hasTriggerType(trigger jobs.TriggerSettings) bool {
	trigger.PauseStatus = ""
	trigger.SqlCondition = nil
	return trigger != jobs.TriggerSettings{}
}

// validateSparkPythonTasks mirrors the Jobs API validation of
// spark_python_task.python_file. The backend only treats a task as git-sourced
// when source == GIT is set explicitly (it does not infer it from the job's
// git_source), so a bare repo-relative python_file is rejected unless the
// task's source is GIT.
func validateSparkPythonTasks(tasks []jobs.Task) *Response {
	for _, task := range tasks {
		if response := validateSparkPythonTask(task.SparkPythonTask); response != nil {
			return response
		}
		if task.ForEachTask != nil {
			if response := validateSparkPythonTask(task.ForEachTask.Task.SparkPythonTask); response != nil {
				return response
			}
		}
	}
	return nil
}

func validateSparkPythonTask(task *jobs.SparkPythonTask) *Response {
	if task == nil || task.Source == jobs.SourceGit || !isRelativePythonFile(task.PythonFile) {
		return nil
	}
	resp := apiError(400, "INVALID_PARAMETER_VALUE",
		fmt.Sprintf("Invalid python file reference: %s. Please visit the Databricks user guide for supported python references", task.PythonFile))
	return &resp
}

// isRelativePythonFile reports whether path is a bare relative path, i.e. neither
// an absolute workspace path (leading "/") nor a scheme-qualified URI (dbfs:/,
// s3://, file://, ...). Those two shapes are the only ones the backend accepts
// for a non-git spark_python_task.
func isRelativePythonFile(path string) bool {
	if path == "" || strings.HasPrefix(path, "/") {
		return false
	}
	if u, err := url.Parse(path); err == nil && u.Scheme != "" {
		return false
	}
	return true
}

func (s *FakeWorkspace) JobsCreate(req Request) Response {
	var request jobs.CreateJob
	if err := json.Unmarshal(req.Body, &request); err != nil {
		return Response{
			StatusCode: 400,
			Body:       fmt.Sprintf("request parsing error: %s", err),
		}
	}
	if response := validateJobGitSource(request.GitSource); response != nil {
		return *response
	}
	if response := validateSparkPythonTasks(request.Tasks); response != nil {
		return *response
	}
	if response := validateJobRunAsAndTrigger(request.RunAs, request.Trigger); response != nil {
		return *response
	}

	defer s.LockUnlock()()

	jobId := s.nextID()

	jobSettings := jobs.JobSettings{}
	if err := jsonConvert(request, &jobSettings); err != nil {
		return Response{
			StatusCode: 400,
			Body:       fmt.Sprintf("Cannot convert request to jobSettings: %s", err),
		}
	}

	if msg := s.applyJobClusterPolicies(&jobSettings); msg != "" {
		return apiError(400, "INVALID_PARAMETER_VALUE", msg)
	}
	jobFixUps(&jobSettings)

	// CreatorUserName field is used by TF to check if the resource exists or not. CreatorUserName should be non-empty for the resource to be considered as "exists"
	// https://github.com/databricks/terraform-provider-databricks/blob/main/permissions/permission_definitions.go#L108
	creator := userForToken(req.Token).UserName
	s.Jobs[jobId] = jobs.Job{
		JobId:           jobId,
		Settings:        &jobSettings,
		CreatorUserName: creator,
		RunAsUserName:   creator,
		CreatedTime:     s.nowMilli(),
	}
	return Response{Body: jobs.CreateResponse{JobId: jobId}}
}

func (s *FakeWorkspace) JobsReset(req Request) Response {
	var request jobs.ResetJob
	if err := json.Unmarshal(req.Body, &request); err != nil {
		return Response{
			StatusCode: 400,
			Body:       fmt.Sprintf("request parsing error: %s", err),
		}
	}
	if response := validateJobGitSource(request.NewSettings.GitSource); response != nil {
		return *response
	}
	if response := validateSparkPythonTasks(request.NewSettings.Tasks); response != nil {
		return *response
	}
	if response := validateJobRunAsAndTrigger(request.NewSettings.RunAs, request.NewSettings.Trigger); response != nil {
		return *response
	}

	defer s.LockUnlock()()

	if msg := s.applyJobClusterPolicies(&request.NewSettings); msg != "" {
		return apiError(400, "INVALID_PARAMETER_VALUE", msg)
	}
	jobFixUps(&request.NewSettings)

	jobId := request.JobId
	prevjob, ok := s.Jobs[jobId]
	if !ok {
		return Response{StatusCode: 403, Body: "{}"}
	}

	// Known cloud quirk (see the test's Badness note): jobs/reset is a full
	// replace, but omitting run_as from new_settings does NOT clear it — cloud
	// keeps the previously configured identity. Mirror that so the local
	// testserver matches cloud against one golden.
	if request.NewSettings.RunAs == nil {
		request.NewSettings.RunAs = prevjob.Settings.RunAs
	}

	s.Jobs[jobId] = jobs.Job{
		JobId:           jobId,
		CreatorUserName: prevjob.CreatorUserName,
		RunAsUserName:   prevjob.RunAsUserName,
		CreatedTime:     prevjob.CreatedTime,
		Settings:        &request.NewSettings,
	}
	return Response{Body: ""}
}

// JobsUpdate updates a job's settings partially, as the Jobs API documents: each top-level
// field of new_settings replaces the job's, except tasks and job_clusters, whose entries
// replace the job's entry of the same task_key or job_cluster_key and are added otherwise.
// fields_to_remove then drops top-level fields, and tasks/<task_key> and
// job_clusters/<job_cluster_key> entries, the only nested fields it can remove.
// Its errors weren't measured on a workspace: a missing job gets the 404 of JobsGet.
func (s *FakeWorkspace) JobsUpdate(req Request) Response {
	var request struct {
		JobId          int64                      `json:"job_id"`
		NewSettings    map[string]json.RawMessage `json:"new_settings"`
		FieldsToRemove []string                   `json:"fields_to_remove"`
	}
	if err := json.Unmarshal(req.Body, &request); err != nil {
		return Response{
			StatusCode: 400,
			Body:       fmt.Sprintf("request parsing error: %s", err),
		}
	}
	for _, field := range request.FieldsToRemove {
		name, key, nested := strings.Cut(field, "/")
		if nested && ((name != "tasks" && name != "job_clusters") || strings.Contains(key, "/")) {
			return apiError(400, "INVALID_PARAMETER_VALUE",
				fmt.Sprintf("Removing nested field %s is not supported.", field))
		}
	}

	defer s.LockUnlock()()

	job, ok := s.Jobs[request.JobId]
	if !ok {
		return Response{
			StatusCode: 404,
			Body:       map[string]string{"message": fmt.Sprintf("Job %d does not exist.", request.JobId)},
		}
	}

	settings, err := updateJobSettings(*job.Settings, request.NewSettings, request.FieldsToRemove)
	if err != nil {
		return Response{
			StatusCode: 400,
			Body:       fmt.Sprintf("request parsing error: %s", err),
		}
	}
	if response := validateJobGitSource(settings.GitSource); response != nil {
		return *response
	}
	if response := validateSparkPythonTasks(settings.Tasks); response != nil {
		return *response
	}
	if response := validateJobRunAsAndTrigger(settings.RunAs, settings.Trigger); response != nil {
		return *response
	}
	if msg := s.applyJobClusterPolicies(&settings); msg != "" {
		return apiError(400, "INVALID_PARAMETER_VALUE", msg)
	}
	jobFixUps(&settings)

	job.Settings = &settings
	s.Jobs[request.JobId] = job
	return Response{}
}

// updateJobSettings applies a jobs/update request to a copy of current, as JobsUpdate
// describes.
func updateJobSettings(current jobs.JobSettings, newSettings map[string]json.RawMessage, fieldsToRemove []string) (jobs.JobSettings, error) {
	// The copy keeps the merge from writing into the stored job's slices.
	var merged, entries jobs.JobSettings
	if err := jsonConvert(current, &merged); err != nil {
		return jobs.JobSettings{}, err
	}
	if err := jsonConvert(newSettings, &entries); err != nil {
		return jobs.JobSettings{}, err
	}
	merged.Tasks = mergeByKey(merged.Tasks, entries.Tasks, func(task jobs.Task) string {
		return task.TaskKey
	})
	merged.JobClusters = mergeByKey(merged.JobClusters, entries.JobClusters, func(cluster jobs.JobCluster) string {
		return cluster.JobClusterKey
	})
	for _, field := range fieldsToRemove {
		if key, ok := strings.CutPrefix(field, "tasks/"); ok {
			merged.Tasks = slices.DeleteFunc(merged.Tasks, func(task jobs.Task) bool {
				return task.TaskKey == key
			})
		} else if key, ok := strings.CutPrefix(field, "job_clusters/"); ok {
			merged.JobClusters = slices.DeleteFunc(merged.JobClusters, func(cluster jobs.JobCluster) bool {
				return cluster.JobClusterKey == key
			})
		}
	}

	// Each other top-level field that new_settings names replaces the job's whole.
	var fields map[string]json.RawMessage
	if err := jsonConvert(merged, &fields); err != nil {
		return jobs.JobSettings{}, err
	}
	for name, value := range newSettings {
		if name != "tasks" && name != "job_clusters" {
			fields[name] = value
		}
	}
	for _, name := range fieldsToRemove {
		delete(fields, name)
	}
	var settings jobs.JobSettings
	if err := jsonConvert(fields, &settings); err != nil {
		return jobs.JobSettings{}, err
	}
	return settings, nil
}

// mergeByKey replaces each entry of current whose key an update shares with that update,
// and appends the other updates.
func mergeByKey[T any](current, updates []T, key func(T) string) []T {
	for _, update := range updates {
		i := slices.IndexFunc(current, func(entry T) bool { return key(entry) == key(update) })
		if i < 0 {
			current = append(current, update)
		} else {
			current[i] = update
		}
	}
	return current
}

func jobFixUps(jobSettings *jobs.JobSettings) {
	if jobSettings.EmailNotifications == nil {
		jobSettings.EmailNotifications = &jobs.JobEmailNotifications{}
	}

	if jobSettings.WebhookNotifications == nil {
		jobSettings.WebhookNotifications = &jobs.WebhookNotifications{}
	}

	jobSettings.ForceSendFields = append(jobSettings.ForceSendFields, "TimeoutSeconds")

	// The real Jobs API accepts trigger.table_update.condition on create/update but
	// does not return it in GET responses; clear it so testserver matches cloud.
	if jobSettings.Trigger != nil && jobSettings.Trigger.TableUpdate != nil {
		jobSettings.Trigger.TableUpdate.Condition = ""
	}

	// Add task-level defaults that match AWS cloud behavior
	for i := range jobSettings.Tasks {
		task := &jobSettings.Tasks[i]

		// Sort depends_on by task_key to simulate the real API which returns
		// dependencies in a different order than submitted.
		slices.SortFunc(task.DependsOn, func(a, b jobs.TaskDependency) int {
			return cmp.Compare(a.TaskKey, b.TaskKey)
		})

		// Set task email notifications to empty struct if not set
		if task.EmailNotifications == nil {
			task.EmailNotifications = &jobs.TaskEmailNotifications{}
		}

		// Set RunIf to ALL_SUCCESS (server-side default)
		if task.RunIf == "" {
			task.RunIf = jobs.RunIfAllSuccess
			task.ForceSendFields = append(task.ForceSendFields, "RunIf")
		}

		// Set TimeoutSeconds to 0 (server-side default)
		task.ForceSendFields = append(task.ForceSendFields, "TimeoutSeconds")

		// Add AWS-specific cluster defaults if new_cluster is present
		if task.NewCluster != nil {
			// Set AWS attributes with server-side defaults
			if task.NewCluster.AwsAttributes == nil {
				task.NewCluster.AwsAttributes = &compute.AwsAttributes{
					Availability: compute.AwsAvailabilitySpotWithFallback,
					ZoneId:       "us-east-1c",
				}
				task.NewCluster.AwsAttributes.ForceSendFields = append(
					task.NewCluster.AwsAttributes.ForceSendFields,
					"Availability",
					"ZoneId",
				)
			}

			// Set data security mode to SINGLE_USER (server-side default)
			if task.NewCluster.DataSecurityMode == "" {
				task.NewCluster.DataSecurityMode = compute.DataSecurityModeSingleUser
				task.NewCluster.ForceSendFields = append(task.NewCluster.ForceSendFields, "DataSecurityMode")
			}

			// Set enable_elastic_disk to false (server-side default)
			task.NewCluster.ForceSendFields = append(task.NewCluster.ForceSendFields, "EnableElasticDisk")

			// The real Jobs API consumes apply_policy_default_values but does not
			// return it in GET responses; clear it so testserver matches cloud.
			clearApplyPolicyDefaultValues(task.NewCluster)
		}

		// Handle for_each_task inner cluster.
		if task.ForEachTask != nil && task.ForEachTask.Task.NewCluster != nil {
			// Same as above: not returned in GET responses.
			clearApplyPolicyDefaultValues(task.ForEachTask.Task.NewCluster)
		}
	}

	// Handle job cluster new_clusters.
	for i := range jobSettings.JobClusters {
		// Same as above: not returned in GET responses.
		clearApplyPolicyDefaultValues(jobSettings.JobClusters[i].NewCluster)
	}
}

// clearApplyPolicyDefaultValues drops apply_policy_default_values from a job's cluster spec.
// Zeroing the value alone is not enough: decoding the request populates ForceSendFields from
// the keys it carried, so a request that set the flag would still serialize it as an explicit
// false instead of omitting it the way the Jobs API does.
func clearApplyPolicyDefaultValues(spec *compute.ClusterSpec) {
	spec.ApplyPolicyDefaultValues = false
	spec.ForceSendFields = slices.DeleteFunc(spec.ForceSendFields, func(field string) bool {
		return field == "ApplyPolicyDefaultValues"
	})
}

// jobsGetTasksPageSize matches the real Databricks API limit of 100 tasks per jobs.get response.
// https://docs.databricks.com/api/workspace/jobs/get
const jobsGetTasksPageSize = 100

func (s *FakeWorkspace) JobsGet(req Request) Response {
	id := req.URL.Query().Get("job_id")
	jobIdInt, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		return Response{
			StatusCode: 400,
			Body:       fmt.Sprintf("Failed to parse job id: %s: %v", err, id),
		}
	}

	defer s.LockUnlock()()

	// The backend checks permissions before existence, so a guest without access
	// gets a permission error rather than a 404, even after the job is deleted.
	if isGuestToken(req.Token) && !s.guestCanViewJob(jobIdInt, userForToken(req.Token).UserName) {
		return jobReadPermissionDenied(userForToken(req.Token).UserName, jobIdInt)
	}

	job, ok := s.Jobs[jobIdInt]
	if !ok {
		// Match the real Jobs API, which echoes the job id in the error message.
		return Response{
			StatusCode: 404,
			Body:       map[string]string{"message": fmt.Sprintf("Job %d does not exist.", jobIdInt)},
		}
	}

	job = setSourceIfNotSet(job)

	// Paginate tasks to match real API behavior: max 100 tasks per response.
	// Use page_token (the offset as a string) to fetch subsequent pages.
	if job.Settings != nil && len(job.Settings.Tasks) > jobsGetTasksPageSize {
		offset := 0
		if pageToken := req.URL.Query().Get("page_token"); pageToken != "" {
			offset, err = strconv.Atoi(pageToken)
			if err != nil {
				return Response{
					StatusCode: 400,
					Body:       fmt.Sprintf("Failed to parse page_token: %s", err),
				}
			}
		}

		settingsCopy := *job.Settings
		job.Settings = &settingsCopy

		tasks := settingsCopy.Tasks
		end := min(offset+jobsGetTasksPageSize, len(tasks))
		job.Settings.Tasks = tasks[offset:end]

		if end < len(tasks) {
			job.HasMore = true
			job.NextPageToken = strconv.Itoa(end)
		}

		// On subsequent pages the real API returns empty arrays for properties
		// that were fully included on the first page.
		if offset > 0 {
			job.Settings.JobClusters = nil
			job.Settings.Environments = nil
			job.Settings.Parameters = nil
		}
	}

	return Response{Body: job}
}

// JobsDelete deletes a job. A guest that can't manage the job gets a permission error, even
// after the job is gone (permission check precedes existence check). The error names the
// levels that pass: Admin (the API's older name for CAN_MANAGE) and Owner.
func (s *FakeWorkspace) JobsDelete(req Request, jobId int64) Response {
	defer s.LockUnlock()()

	principal := userForToken(req.Token).UserName
	if isGuestToken(req.Token) && !s.guestCanManage("jobs", strconv.FormatInt(jobId, 10), principal) {
		return jobDeletePermissionDenied(principal, jobId)
	}

	if _, ok := s.Jobs[jobId]; !ok {
		return Response{StatusCode: 404}
	}
	delete(s.Jobs, jobId)
	return Response{}
}

const permissionDeniedErrorCode = "PERMISSION_DENIED"

func jobPermissionDenied(message string) Response {
	return apiError(403, permissionDeniedErrorCode, message)
}

// jobManagePermissionDenied is returned for a guest's permissions request on a job that it
// can't manage. ElasticJobId mirrors the backend error's identifier shape.
func jobManagePermissionDenied(principal string, jobId int64) Response {
	return jobPermissionDenied(fmt.Sprintf("%s does not have Manage permissions on Job with ID: ElasticJobId(%d). Please contact the owner or an administrator for access.", principal, jobId))
}

func jobReadPermissionDenied(principal string, jobId int64) Response {
	return jobPermissionDenied(fmt.Sprintf("User %s does not have View or Admin or Manage Run or Owner permissions on job %d", principal, jobId))
}

func jobDeletePermissionDenied(principal string, jobId int64) Response {
	return jobPermissionDenied(fmt.Sprintf("User %s does not have Admin or Owner permissions on job %d", principal, jobId))
}

// JobsList lists the jobs, filtered by the name query parameter like the Jobs API: an exact,
// case-insensitive match.
func (s *FakeWorkspace) JobsList(req Request) Response {
	defer s.LockUnlock()()

	query := req.URL.Query()
	name := query.Get("name")
	expandTasks := query.Get("expand_tasks") == "true"
	list := make([]jobs.BaseJob, 0, len(s.Jobs))
	for _, job := range s.Jobs {
		if name != "" && (job.Settings == nil || !strings.EqualFold(job.Settings.Name, name)) {
			continue
		}
		job = setSourceIfNotSet(job)
		baseJob := jobs.BaseJob{}
		if err := jsonConvert(job, &baseJob); err != nil {
			return Response{
				StatusCode: 400,
				Body:       fmt.Sprintf("failed to convert job to base job: %s", err),
			}
		}
		// Expanded jobs with more than 100 tasks need jobs/get for the rest.
		if expandTasks && baseJob.Settings != nil &&
			len(baseJob.Settings.Tasks) > jobsGetTasksPageSize {
			baseJob.Settings.Tasks = baseJob.Settings.Tasks[:jobsGetTasksPageSize]
			baseJob.HasMore = true
		}
		list = append(list, baseJob)
	}

	slices.SortFunc(list, func(a, b jobs.BaseJob) int { return cmp.Compare(a.JobId, b.JobId) })
	return Response{Body: jobs.ListJobsResponse{Jobs: list}}
}

// installTaskLibrariesOnCluster records a task's libraries on its existing (all-purpose) cluster,
// mirroring the Jobs service, which installs task libraries via the Libraries API when a run starts.
// Cluster-status then reports them, matching cloud (where they are cluster-wide, so other jobs and
// interactive sessions see them too). Callers must hold the workspace lock.
func (s *FakeWorkspace) installTaskLibrariesOnCluster(task jobs.Task) {
	if task.ExistingClusterId == "" || len(task.Libraries) == 0 {
		return
	}
	installed := s.ClusterLibraries[task.ExistingClusterId]
	for _, lib := range task.Libraries {
		if !containsLibrary(installed, lib) {
			installed = append(installed, lib)
		}
	}
	s.ClusterLibraries[task.ExistingClusterId] = installed
}

func (s *FakeWorkspace) JobsRunNow(req Request) Response {
	var request jobs.RunNow
	if err := json.Unmarshal(req.Body, &request); err != nil {
		return Response{
			StatusCode: 400,
			Body:       fmt.Sprintf("request parsing error: %s", err),
		}
	}

	defer s.LockUnlock()()

	job, ok := s.Jobs[request.JobId]
	if !ok {
		return Response{StatusCode: 404}
	}

	// A resent request with the same non-empty token returns the run that token started.
	if request.IdempotencyToken != "" {
		if runId, ok := s.JobRunIdempotency[request.IdempotencyToken]; ok {
			return Response{Body: jobs.RunNowResponse{RunId: runId}}
		}
	}

	runId := s.nextID()
	runName := "run-name"
	if job.Settings != nil && job.Settings.Name != "" {
		runName = job.Settings.Name
	}

	// Build task list with individual RunIds, mirroring cloud behavior.
	// Execute PythonWheelTasks locally and store their output.
	var tasks []jobs.RunTask
	if job.Settings != nil {
		results := map[string]jobs.RunResultState{}
		for _, t := range tasksInRunOrder(job.Settings.Tasks) {
			// Mirror the Jobs service installing a task's libraries on its existing
			// (all-purpose) cluster at run time, so cluster-status reports them like on cloud.
			s.installTaskLibrariesOnCluster(t)

			taskRunId := s.nextID()
			taskRun := jobs.RunTask{
				RunId:                  taskRunId,
				TaskKey:                t.TaskKey,
				DependsOn:              t.DependsOn,
				CleanRoomsNotebookTask: t.CleanRoomsNotebookTask,
				State: &jobs.RunState{
					LifeCycleState: jobs.RunLifeCycleStateTerminated,
					ResultState:    jobs.RunResultStateSuccess,
				},
			}
			tasks = append(tasks, taskRun)
			s.recordTaskRunNotebook(taskRunId, t.NotebookTask)

			if upstreamFailed(t, results) {
				*taskRun.State = upstreamFailedState
				s.JobRunOutputs[taskRunId] = jobs.RunOutput{Error: upstreamFailedOutputError}
				results[t.TaskKey] = taskRun.State.ResultState
				continue
			}

			var logs string
			var notebookResult *string
			var err error

			if t.PythonWheelTask != nil {
				// Apply python_params override from RunNow request if provided
				taskToExecute := t
				if len(request.PythonParams) > 0 {
					taskToExecute.PythonWheelTask.Parameters = request.PythonParams
				}
				logs, err = s.executePythonWheelTask(job.Settings, taskToExecute)
			} else if t.NotebookTask != nil {
				notebookResult, err = s.executeNotebookTask(job.Settings, t, request.NotebookParams)
			} else if t.SparkPythonTask != nil {
				logs, err = s.executeSparkPythonTask(job.Settings, t)
			}

			switch {
			case errors.Is(err, errNoCodeInWorkspace):
				// Nothing ran, so the task keeps its SUCCESS state.
			case err != nil:
				taskRun.State.ResultState = jobs.RunResultStateFailed
				taskRun.State.StateMessage = taskFailureMessage
				runOutput := jobs.RunOutput{Error: err.Error()}
				// A task this server could not even start (e.g. uv failed) has no
				// traceback to report.
				if failure, ok := errors.AsType[*taskFailure](err); ok {
					runOutput.ErrorTrace = failure.trace
					// A notebook that fails before dbutils.notebook.exit has an empty output, too.
					if t.NotebookTask != nil {
						runOutput.NotebookOutput = &jobs.NotebookOutput{}
					}
				}
				s.JobRunOutputs[taskRunId] = runOutput
			case t.NotebookTask != nil:
				// The Jobs API has no logs for a notebook task: only the dbutils.notebook.exit
				// value, and an empty notebook_output without one. An exit with "" still sends it.
				output := &jobs.NotebookOutput{}
				if notebookResult != nil {
					output.Result = *notebookResult
					output.ForceSendFields = []string{"Result"}
				}
				s.JobRunOutputs[taskRunId] = jobs.RunOutput{NotebookOutput: output}
			case logs != "":
				s.JobRunOutputs[taskRunId] = jobs.RunOutput{
					Logs: logs,
				}
			}
			results[t.TaskKey] = taskRun.State.ResultState
		}
		// Tasks run in dependency order, but the run lists them as the job does.
		position := map[string]int{}
		for i, t := range job.Settings.Tasks {
			position[t.TaskKey] = i
		}
		slices.SortStableFunc(tasks, func(a, b jobs.RunTask) int {
			return cmp.Compare(position[a.TaskKey], position[b.TaskKey])
		})
	}

	s.JobRuns[runId] = jobs.Run{
		RunId:                runId,
		JobId:                request.JobId,
		State:                &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateRunning},
		RunPageUrl:           fmt.Sprintf("%s/?o=%d#job/%d/run/%d", s.url, TestWorkspaceID, request.JobId, runId),
		RunType:              jobs.RunTypeJobRun,
		RunName:              runName,
		Tasks:                tasks,
		JobParameters:        runJobParameters(job.Settings, request.JobParameters),
		OverridingParameters: runOverridingParameters(request),
	}

	if request.IdempotencyToken != "" {
		s.JobRunIdempotency[request.IdempotencyToken] = runId
	}

	return Response{Body: jobs.RunNowResponse{RunId: runId}}
}

// runJobParameters mirrors how GetRun resolves job-level parameters: every
// parameter the job defines, with the run's overrides applied on top, sorted by
// name for deterministic output.
func runJobParameters(settings *jobs.JobSettings, overrides map[string]string) []jobs.JobParameter {
	resolved := map[string]jobs.JobParameter{}
	if settings != nil {
		for _, p := range settings.Parameters {
			resolved[p.Name] = jobs.JobParameter{Name: p.Name, Default: p.Default, Value: p.Default}
		}
	}
	for name, value := range overrides {
		p := resolved[name]
		p.Name = name
		p.Value = value
		resolved[name] = p
	}
	if len(resolved) == 0 {
		return nil
	}
	result := make([]jobs.JobParameter, 0, len(resolved))
	for _, p := range resolved {
		result = append(result, p)
	}
	slices.SortFunc(result, func(a, b jobs.JobParameter) int {
		return cmp.Compare(a.Name, b.Name)
	})
	return result
}

// runOverridingParameters mirrors how GetRun echoes the run's overriding
// parameters. Returns nil when the request set none.
func runOverridingParameters(request jobs.RunNow) *jobs.RunParameters {
	p := jobs.RunParameters{
		DbtCommands:       request.DbtCommands,
		JarParams:         request.JarParams,
		NotebookParams:    request.NotebookParams,
		PipelineParams:    request.PipelineParams,
		PythonNamedParams: request.PythonNamedParams,
		PythonParams:      request.PythonParams,
		SparkSubmitParams: request.SparkSubmitParams,
		SqlParams:         request.SqlParams,
	}
	if len(p.DbtCommands) == 0 && len(p.JarParams) == 0 && len(p.NotebookParams) == 0 &&
		p.PipelineParams == nil && len(p.PythonNamedParams) == 0 && len(p.PythonParams) == 0 &&
		len(p.SparkSubmitParams) == 0 && len(p.SqlParams) == 0 {
		return nil
	}
	return &p
}

// JobsSubmit handles jobs/runs/submit, the one-time run endpoint used by
// `databricks ssh connect` (via client.Jobs.Submit) and the generic
// `databricks jobs submit` command. It records the submitted spec and returns a
// run ID so acceptance tests can assert the request body (e.g. the serverless
// environments / base_environment) and poll runs/get for the resulting run.
//
// Unlike JobsRunNow, the submitted tasks are not executed locally: the SSH
// bootstrap submits a notebook task that only exists in the workspace, and the
// value of this handler for tests is the recorded request, not task output.
func (s *FakeWorkspace) JobsSubmit(req Request) Response {
	var request jobs.SubmitRun
	if err := json.Unmarshal(req.Body, &request); err != nil {
		return Response{
			StatusCode: 400,
			Body:       fmt.Sprintf("request parsing error: %s", err),
		}
	}
	if response := validateJobGitSource(request.GitSource); response != nil {
		return *response
	}

	// The pinned SDK's jobs.Compute drops accelerator_pool_id, so the pools are read from the raw body.
	var rawTasks struct {
		Tasks []struct {
			Compute struct {
				AcceleratorPoolID string `json:"accelerator_pool_id"`
			} `json:"compute"`
		} `json:"tasks"`
	}
	if err := json.Unmarshal(req.Body, &rawTasks); err != nil {
		return Response{
			StatusCode: 400,
			Body:       fmt.Sprintf("request parsing error: %s", err),
		}
	}

	defer s.LockUnlock()()

	runId := s.nextID()

	// The default run name for one-time runs is "Untitled" (Jobs API behavior).
	runName := cmp.Or(request.RunName, "Untitled")

	// Report each task as RUNNING in both the V1 (state) and V2 (status) shapes.
	// The generic `jobs submit` waiter polls the V1 run-level state, which
	// JobsGetRun drives to TERMINATED on the next poll, while `ssh connect`'s
	// waitForJobToStart polls the V2 per-task status.
	var tasks []jobs.RunTask
	for i, t := range request.Tasks {
		taskRunId := s.nextID()
		s.recordTaskRunNotebook(taskRunId, t.NotebookTask)
		s.taskPools[taskRunId] = rawTasks.Tasks[i].Compute.AcceleratorPoolID
		tasks = append(tasks, jobs.RunTask{
			RunId:                  taskRunId,
			TaskKey:                t.TaskKey,
			CleanRoomsNotebookTask: t.CleanRoomsNotebookTask,
			State: &jobs.RunState{
				LifeCycleState: jobs.RunLifeCycleStateRunning,
			},
			Status: &jobs.RunStatus{
				State: jobs.RunLifecycleStateV2StateRunning,
			},
		})
	}

	s.JobRuns[runId] = jobs.Run{
		RunId:      runId,
		State:      &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateRunning},
		RunPageUrl: fmt.Sprintf("%s/?o=%d#job/run/%d", s.url, TestWorkspaceID, runId),
		RunType:    jobs.RunTypeSubmitRun,
		RunName:    runName,
		Tasks:      tasks,
	}

	// No tunnel server runs locally, so synthesize the metadata.json it would
	// publish; `ssh connect` polls for it before connecting.
	if strings.HasPrefix(runName, sshTunnelBootstrapRunPrefix) {
		s.writeSSHTunnelMetadata(request, tasks, runId)
	}

	return Response{Body: jobs.SubmitRunResponse{RunId: runId}}
}

const (
	sshTunnelBootstrapRunPrefix = "ssh-server-bootstrap-"
	sshTunnelBootstrapNotebook  = "ssh-server-bootstrap"
	sshTunnelServerPort         = 7772
	sshTunnelClusterID          = "1234-567890-serverless"

	// sshTunnelFeatureDisabledBody is the driver proxy's refusal while port forwarding to
	// serverless compute is disabled: a JSON string, not the usual error object.
	sshTunnelFeatureDisabledBody = `"FEATURE_DISABLED: An administrator has disabled port forwarding to serverless compute ` +
		"for this workspace, which includes the SSH tunnel used by `databricks ssh connect`\""
)

// writeSSHTunnelMetadata publishes the metadata.json a real tunnel server would
// write next to the bootstrap notebook, and the host key it would publish to the
// session's secret scope. tasks are the run's tasks, in the order of request.Tasks, and runID
// is the submitted run. Callers must hold the workspace lock.
func (s *FakeWorkspace) writeSSHTunnelMetadata(request jobs.SubmitRun, tasks []jobs.RunTask, runID int64) {
	for i, t := range request.Tasks {
		if t.NotebookTask == nil {
			continue
		}
		metadataPath := strings.TrimSuffix(t.NotebookTask.NotebookPath, sshTunnelBootstrapNotebook) + "metadata.json"
		params := t.NotebookTask.BaseParameters
		fields := map[string]any{
			"port":       sshTunnelServerPort,
			"cluster_id": sshTunnelClusterID,
		}
		// Record the environment the job was submitted with, as the real server does, so a
		// reconnect can match it.
		if v := params["baseEnvironment"]; v != "" {
			fields["base_environment"] = v
		}
		if v, err := strconv.Atoi(params["environmentVersion"]); err == nil {
			fields["environment_version"] = v
		}
		if v := params["accelerator"]; v != "" {
			fields["accelerator"] = v
		}
		// The real server records the pool its run reports, which is what runs/get returns for the
		// task, and marks a requested pool the run doesn't report as unconfirmed.
		reported := s.taskPools[tasks[i].RunId]
		if reported != "" {
			fields["accelerator_pool_id"] = reported
		}
		if params["acceleratorPoolId"] != "" {
			fields["job_run_id"] = runID
		}
		// Record the lifecycle settings the job was submitted with, as the real server does, so a
		// reconnect that asks for different ones can warn.
		if v, err := strconv.Atoi(params["maxClients"]); err == nil {
			fields["max_clients"] = v
		}
		if v, err := time.ParseDuration(params["shutdownDelay"]); err == nil {
			fields["shutdown_delay"] = int64(v)
		}
		if v, err := time.ParseDuration(params["serverTimeout"]); err == nil {
			fields["server_timeout"] = int64(v)
		}
		fields["lifecycle_recorded"] = true
		if params["serverless"] == "true" {
			fields["environment_recorded"] = true
			fields["accelerator_pool_recorded"] = params["acceleratorPoolId"] == "" || reported != ""
		}
		metadata, err := json.Marshal(fields)
		if err != nil {
			continue
		}
		s.files[metadataPath] = FileEntry{
			Info: workspace.ObjectInfo{ObjectType: "FILE", Path: metadataPath},
			Data: metadata,
		}
		s.publishSSHTunnelHostKey(t.NotebookTask.BaseParameters["secretScopeName"])
	}
}

// publishSSHTunnelHostKey stores the tunnel host key's public half in the session's
// secret scope, the way the real server does at startup, so the client can pin it.
// Callers must hold the workspace lock.
func (s *FakeWorkspace) publishSSHTunnelHostKey(scope string) {
	if scope == "" {
		return
	}
	if _, err := s.ensureSSHTunnelHostKey(); err != nil {
		return
	}
	if s.Secrets[scope] == nil {
		s.Secrets[scope] = make(map[string]string)
	}
	s.Secrets[scope][sshServerPublicKeySecretKey] = string(s.sshTunnelHostPublicKey)
}

// executePythonWheelTask runs a python wheel task locally using uv.
// For tasks using existing_cluster_id, the venv is cached per cluster to match
// cloud behavior where libraries are cached on running clusters.
// For serverless tasks (environment_key), dependencies are loaded from the environment spec.
func (s *FakeWorkspace) executePythonWheelTask(jobSettings *jobs.JobSettings, task jobs.Task) (string, error) {
	env, cleanup, err := s.getOrCreateClusterEnv(task)
	if err != nil {
		return "", err
	}
	if cleanup != nil {
		defer cleanup()
	}

	if err := s.installWheels(env, taskWheels(jobSettings, task)); err != nil {
		return "", err
	}

	if len(env.installedLibs) == 0 {
		return "", fmt.Errorf("%w: no wheel libraries found in task", errNoCodeInWorkspace)
	}

	// Run the entry point using runpy with sys.argv[0] set to the package name,
	// matching Databricks cloud behavior.
	wt := task.PythonWheelTask
	script := fmt.Sprintf("import sys; sys.argv[0] = %q; from runpy import run_module; run_module(%q, run_name='__main__')", wt.PackageName, wt.PackageName)
	runArgs := []string{"-c", script}
	runArgs = append(runArgs, wt.Parameters...)

	cmd := exec.Command(venvPython(env.venvDir), runArgs...)
	if len(wt.NamedParameters) > 0 {
		cmd.Env = os.Environ()
		names := slices.Collect(maps.Keys(wt.NamedParameters))
		sortIfRecorded(s, names, func(name string) string { return name })
		for _, k := range names {
			cmd.Args = append(cmd.Args, fmt.Sprintf("--%s=%s", k, wt.NamedParameters[k]))
		}
	}

	cleanupRuntime, err := s.prepareTaskProcess(cmd, jobSettings, task)
	if err != nil {
		return "", err
	}
	defer cleanupRuntime()

	output, err := s.runTaskProcess(cmd)
	if err != nil {
		return string(output), newTaskFailure(err, string(output))
	}

	// Normalize trailing newlines to match cloud behavior (exactly one trailing newline)
	return strings.TrimRight(string(output), "\r\n") + "\n", nil
}

// taskWheels returns the wheels a task installs: its libraries on a cluster,
// or the dependencies of its environment on serverless.
func taskWheels(jobSettings *jobs.JobSettings, task jobs.Task) []string {
	var whlPaths []string
	if len(task.Libraries) > 0 {
		// Cluster-based task with libraries
		for _, lib := range task.Libraries {
			if lib.Whl != "" {
				whlPaths = append(whlPaths, lib.Whl)
			}
		}
	} else if task.EnvironmentKey != "" && jobSettings != nil {
		// Serverless task with environment_key
		for _, envItem := range jobSettings.Environments {
			if envItem.EnvironmentKey == task.EnvironmentKey && envItem.Spec != nil {
				whlPaths = append(whlPaths, envItem.Spec.Dependencies...)
				break
			}
		}
	}
	return whlPaths
}

// installWheels installs the workspace wheels at whlPaths into env.
func (s *FakeWorkspace) installWheels(env *clusterEnv, whlPaths []string) error {
	// Install only wheels not yet present in this cluster env,
	// matching cloud behavior where same library path is not reinstalled.
	var newWhlPaths []string
	for _, whlPath := range whlPaths {
		// A dependency may carry a pip extras suffix (e.g. "foo.whl[train]").
		// The uploaded file is stored under the bare name, so strip the suffix to
		// locate it. We install the bare wheel; extras only affect which transitive
		// deps cloud pulls, which this offline install does not model.
		filePath, _ := patchwheel.SplitWheelExtras(whlPath)
		if env.installedLibs[filePath] {
			continue
		}
		data := s.files[filePath].Data
		if len(data) == 0 {
			return fmt.Errorf("%w: wheel file not found in workspace: %s", errNoCodeInWorkspace, filePath)
		}
		localPath := filepath.Join(env.dir, filepath.Base(filePath))
		if err := os.WriteFile(localPath, data, 0o644); err != nil {
			return fmt.Errorf("failed to write wheel file: %w", err)
		}
		newWhlPaths = append(newWhlPaths, localPath)
		env.installedLibs[filePath] = true
	}

	if len(newWhlPaths) > 0 {
		installArgs := []string{"pip", "install", "-q", "--python", venvPython(env.venvDir)}
		installArgs = append(installArgs, newWhlPaths...)
		if out, err := exec.Command("uv", installArgs...).CombinedOutput(); err != nil {
			return fmt.Errorf("uv pip install failed: %w\n%s", err, out)
		}
	}
	return nil
}

// executeNotebookTask executes a notebook task by running the notebook as a Python script.
// The wrapper feature transforms python_wheel_task into notebook_task that calls the wheel.
// It returns the value the notebook passed to dbutils.notebook.exit (possibly empty), or nil if
// it didn't call it.
func (s *FakeWorkspace) executeNotebookTask(jobSettings *jobs.JobSettings, task jobs.Task, notebookParams map[string]string) (*string, error) {
	if task.NotebookTask == nil {
		return nil, errors.New("task has no notebook_task")
	}

	// Read notebook file from workspace (lock already held by caller)
	notebookPath := task.NotebookTask.NotebookPath
	if !strings.HasPrefix(notebookPath, "/") {
		notebookPath = "/" + notebookPath
	}

	// Try both with and without .py extension (notebooks are stored with .py but referenced without)
	notebookData := s.files[notebookPath].Data
	if len(notebookData) == 0 {
		notebookData = s.files[notebookPath+".py"].Data
	}
	if len(notebookData) == 0 {
		return nil, fmt.Errorf("%w: notebook not found in workspace: %s (also tried .py)", errNoCodeInWorkspace, notebookPath)
	}

	// Create a temporary Python environment for notebook execution
	tmpDir, err := os.MkdirTemp("", "notebook-task-*")
	if err != nil {
		return nil, fmt.Errorf("failed to create temp dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	// Preprocess notebook to extract wheel paths and remove Databricks-specific syntax
	processedNotebook, whlPaths := s.preprocessNotebook(string(notebookData), notebookParams)

	// Write processed notebook to temp file
	notebookFile := filepath.Join(tmpDir, "notebook.py")
	if err := os.WriteFile(notebookFile, []byte(processedNotebook), 0o644); err != nil {
		return nil, fmt.Errorf("failed to write notebook file: %w", err)
	}

	// Determine Python version from cluster config
	pythonVersion := sparkVersionToPython(task)

	// Create venv for notebook execution
	venvDir := filepath.Join(tmpDir, ".venv")
	uvArgs := []string{"venv", "-q", "--python", pythonVersion, venvDir}
	if out, err := exec.Command("uv", uvArgs...).CombinedOutput(); err != nil {
		return nil, fmt.Errorf("uv venv failed: %w\n%s", err, out)
	}

	// Install wheels from %pip commands
	if len(whlPaths) > 0 {
		var localWhlPaths []string
		for _, whlPath := range whlPaths {
			// Read wheel from workspace
			data := s.files[whlPath].Data
			if len(data) == 0 {
				return nil, fmt.Errorf("wheel file not found in workspace: %s", whlPath)
			}
			localPath := filepath.Join(tmpDir, filepath.Base(whlPath))
			if err := os.WriteFile(localPath, data, 0o644); err != nil {
				return nil, fmt.Errorf("failed to write wheel file: %w", err)
			}
			localWhlPaths = append(localWhlPaths, localPath)
		}

		installArgs := []string{"pip", "install", "-q", "--python", venvPython(venvDir)}
		installArgs = append(installArgs, localWhlPaths...)
		if out, err := exec.Command("uv", installArgs...).CombinedOutput(); err != nil {
			return nil, fmt.Errorf("uv pip install failed: %w\n%s", err, out)
		}
	}

	// Execute notebook with Python
	cmd := exec.Command(venvPython(venvDir), notebookFile)

	// Add testserver directory to PYTHONPATH so dbutils.py can be imported
	_, filename, _, _ := runtime.Caller(0)
	testserverDir := filepath.Dir(filename)
	exitFile := filepath.Join(tmpDir, "notebook-exit-value")
	cmd.Env = append(os.Environ(), "PYTHONPATH="+testserverDir, "TESTSERVER_NOTEBOOK_EXIT_FILE="+exitFile)
	cleanupRuntime, err := s.prepareTaskProcess(cmd, jobSettings, task)
	if err != nil {
		return nil, err
	}
	defer cleanupRuntime()

	output, err := s.runTaskProcess(cmd)
	if err != nil {
		return nil, newTaskFailure(err, string(output))
	}

	// dbutils.notebook.exit wrote its value verbatim: the Jobs API returns it as is.
	exitValue, err := os.ReadFile(exitFile)
	if err == nil {
		result := string(exitValue)
		return &result, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("failed to read notebook exit value: %w", err)
	}
	return nil, nil
}

// executeSparkPythonTask runs a spark_python_task locally by reading the
// python_file from the workspace and executing it in a uv-created venv.
// For tasks using existing_cluster_id, the venv is cached per cluster to match
// cloud behavior where libraries are cached on running clusters.
func (s *FakeWorkspace) executeSparkPythonTask(jobSettings *jobs.JobSettings, task jobs.Task) (string, error) {
	if task.SparkPythonTask == nil {
		return "", errors.New("task has no spark_python_task")
	}

	// Read python file from workspace (lock already held by caller)
	pythonPath := task.SparkPythonTask.PythonFile
	if !strings.HasPrefix(pythonPath, "/") {
		pythonPath = "/" + pythonPath
	}

	pythonData := s.files[pythonPath].Data
	if len(pythonData) == 0 {
		return "", fmt.Errorf("%w: python file not found in workspace: %s", errNoCodeInWorkspace, pythonPath)
	}

	env, cleanup, err := s.getOrCreateClusterEnv(task)
	if err != nil {
		return "", err
	}
	if cleanup != nil {
		defer cleanup()
	}

	// Write python file into the cluster env so it can be executed by the venv.
	pythonFile := filepath.Join(env.dir, filepath.Base(pythonPath))
	if err := os.WriteFile(pythonFile, pythonData, 0o644); err != nil {
		return "", fmt.Errorf("failed to write python file: %w", err)
	}

	// The task's wheels: its environment's on serverless, its libraries on a cluster.
	// Other dependencies, such as PyPI packages, need the network, which this offline
	// run does not model.
	var whlPaths []string
	for _, dep := range taskWheels(jobSettings, task) {
		if filePath, _ := patchwheel.SplitWheelExtras(dep); strings.HasSuffix(filePath, ".whl") {
			whlPaths = append(whlPaths, dep)
		}
	}
	if err := s.installWheels(env, whlPaths); err != nil {
		return "", err
	}

	runArgs := []string{pythonFile}
	runArgs = append(runArgs, task.SparkPythonTask.Parameters...)

	cmd := exec.Command(venvPython(env.venvDir), runArgs...)
	cleanupRuntime, err := s.prepareTaskProcess(cmd, jobSettings, task)
	if err != nil {
		return "", err
	}
	defer cleanupRuntime()

	output, err := s.runTaskProcess(cmd)
	if err != nil {
		return string(output), newTaskFailure(err, string(output))
	}

	// Normalize trailing newlines to match cloud behavior (exactly one trailing newline)
	return strings.TrimRight(string(output), "\r\n") + "\n", nil
}

// getOrCreateClusterEnv returns a cached venv for existing clusters or creates
// a fresh one for new clusters. The cleanup function is non-nil only for new
// clusters (whose venvs should be removed after use).
func (s *FakeWorkspace) getOrCreateClusterEnv(task jobs.Task) (*clusterEnv, func(), error) {
	clusterID := task.ExistingClusterId

	if clusterID != "" {
		if env, ok := s.clusterVenvs[clusterID]; ok {
			return env, nil, nil
		}
	}

	tmpDir, err := os.MkdirTemp("", "wheel-task-*")
	if err != nil {
		return nil, nil, fmt.Errorf("failed to create temp dir: %w", err)
	}

	pythonVersion := sparkVersionToPython(task)
	venvDir := filepath.Join(tmpDir, ".venv")

	uvArgs := []string{"venv", "-q", "--python", pythonVersion, venvDir}
	if out, err := exec.Command("uv", uvArgs...).CombinedOutput(); err != nil {
		os.RemoveAll(tmpDir)
		return nil, nil, fmt.Errorf("uv venv failed: %w\n%s", err, out)
	}

	env := &clusterEnv{
		dir:           tmpDir,
		venvDir:       venvDir,
		installedLibs: map[string]bool{},
	}

	// Cache venv for existing clusters; use cleanup for new clusters.
	if clusterID != "" {
		s.clusterVenvs[clusterID] = env
		return env, nil, nil
	}

	return env, func() { os.RemoveAll(tmpDir) }, nil
}

// sparkVersionToPython maps Databricks Runtime spark_version to Python version.
func sparkVersionToPython(task jobs.Task) string {
	sv := ""
	if task.NewCluster != nil {
		sv = task.NewCluster.SparkVersion
	}

	// Extract major version from strings like "13.3.x-snapshot-scala2.12" or "15.4.x-scala2.12".
	parts := strings.SplitN(sv, ".", 2)
	if len(parts) >= 1 {
		major, err := strconv.Atoi(parts[0])
		if err == nil {
			switch {
			case major >= 16:
				return "3.12"
			case major >= 15:
				return "3.11"
			case major >= 13:
				return "3.10"
			default:
				return "3.9"
			}
		}
	}

	return "3.10"
}

// tasksInRunOrder orders tasks so that each comes after the tasks it depends on,
// keeping the job's order otherwise, so a task can see how its upstream tasks ended.
func tasksInRunOrder(tasks []jobs.Task) []jobs.Task {
	ordered := make([]jobs.Task, 0, len(tasks))
	// Tracked by index: this server stores jobs with duplicate task keys.
	placed := make([]bool, len(tasks))
	done := map[string]bool{}
	for len(ordered) < len(tasks) {
		progressed := false
		for i, t := range tasks {
			if placed[i] || slices.ContainsFunc(t.DependsOn, func(dep jobs.TaskDependency) bool { return !done[dep.TaskKey] }) {
				continue
			}
			ordered = append(ordered, t)
			placed[i] = true
			done[t.TaskKey] = true
			progressed = true
		}
		if !progressed {
			// A cycle or a dependency on a task the job doesn't have, which the Jobs API rejects
			// but this server stores: run the rest in job order.
			for i, t := range tasks {
				if !placed[i] {
					ordered = append(ordered, t)
					placed[i] = true
				}
			}
		}
	}
	return ordered
}

// upstreamFailedState is how the Jobs API reports a task it skipped because an upstream
// task failed. Measured on serverless.
var upstreamFailedState = jobs.RunState{
	LifeCycleState: jobs.RunLifeCycleStateSkipped,
	ResultState:    jobs.RunResultStateUpstreamFailed,
	StateMessage:   "An upstream task failed.",
}

// upstreamFailedOutputError is what jobs/runs/get-output reports for such a task. Measured on serverless.
const upstreamFailedOutputError = "Run result unavailable: The task was skipped because not all its dependencies were executed and succeeded."

// upstreamFailed reports whether the Jobs API would skip the task because an upstream task
// did not succeed. Only the default run_if, ALL_SUCCESS, is modeled; a task with any other
// condition (e.g. ALL_DONE) runs.
func upstreamFailed(task jobs.Task, results map[string]jobs.RunResultState) bool {
	if task.RunIf != jobs.RunIfAllSuccess {
		return false
	}
	return slices.ContainsFunc(task.DependsOn, func(dep jobs.TaskDependency) bool {
		return results[dep.TaskKey] != jobs.RunResultStateSuccess
	})
}

// terminateRun completes the run, rolling task outcomes up into the run-level
// state the way the Jobs API does: the leaf tasks decide the outcome. When they all
// succeed, failed tasks upstream only downgrade the run to SUCCESS_WITH_FAILURES.
// Otherwise the run fails and reports INTERNAL_ERROR in the deprecated
// life_cycle_state even though its tasks are TERMINATED (status.state is
// TERMINATED with RUN_EXECUTION_ERROR).
func terminateRun(run *jobs.Run) {
	for i := range run.Tasks {
		// Tasks that were never executed (jobs/runs/submit) are still running.
		if run.Tasks[i].State.LifeCycleState != jobs.RunLifeCycleStateTerminated &&
			run.Tasks[i].State.LifeCycleState != jobs.RunLifeCycleStateSkipped {
			run.Tasks[i].State.LifeCycleState = jobs.RunLifeCycleStateTerminated
			run.Tasks[i].State.ResultState = jobs.RunResultStateSuccess
		}
	}

	run.State = &jobs.RunState{
		LifeCycleState: jobs.RunLifeCycleStateTerminated,
		ResultState:    jobs.RunResultStateSuccess,
	}

	hasDownstream := map[string]bool{}
	for _, task := range run.Tasks {
		for _, dep := range task.DependsOn {
			hasDownstream[dep.TaskKey] = true
		}
	}
	failed := 0
	leavesSucceeded := true
	for _, task := range run.Tasks {
		if task.State.ResultState != jobs.RunResultStateSuccess {
			failed++
			leavesSucceeded = leavesSucceeded && hasDownstream[task.TaskKey]
		}
	}
	if failed > 0 && leavesSucceeded {
		run.State.ResultState = jobs.RunResultStateSuccessWithFailures
		// Tasks skipped because their upstream failed count as failed too.
		plural := ""
		if failed > 1 {
			plural = "s"
		}
		run.State.StateMessage = fmt.Sprintf("The job run succeeded with %d failed task%s", failed, plural)
		return
	}

	for _, task := range run.Tasks {
		// A skipped task never ran: name the task that failed, wherever the job lists it.
		if task.State.ResultState != jobs.RunResultStateSuccess && task.State.LifeCycleState != jobs.RunLifeCycleStateSkipped {
			run.State.LifeCycleState = jobs.RunLifeCycleStateInternalError
			run.State.ResultState = task.State.ResultState
			run.State.StateMessage = fmt.Sprintf("Task %s failed with message: %s.", task.TaskKey, taskFailureMessage)
			return
		}
	}
}

// JobsListRuns filters by job_id and active_only like the Jobs API, which "bundle deploy" relies on
// to tell whether a job is running (fail_on_active_runs). Listing does not advance a run's state.
// https://docs.databricks.com/api/workspace/jobs/listruns
func (s *FakeWorkspace) JobsListRuns(req Request) Response {
	query := req.URL.Query()
	var jobID int64
	if value := query.Get("job_id"); value != "" {
		var err error
		jobID, err = strconv.ParseInt(value, 10, 64)
		if err != nil {
			return Response{StatusCode: 400, Body: fmt.Sprintf("Failed to parse job id: %s: %v", value, err)}
		}
	}
	activeOnly := query.Get("active_only") == "true"

	defer s.LockUnlock()()

	var runs []jobs.Run
	for _, runID := range slices.Sorted(maps.Keys(s.JobRuns)) {
		run := s.JobRuns[runID]
		if jobID != 0 && run.JobId != jobID {
			continue
		}
		if activeOnly && !isActiveRun(run) {
			continue
		}
		runs = append(runs, run)
	}
	return Response{Body: map[string]any{"runs": runs}}
}

// isActiveRun reports whether a run has not reached a terminal life cycle state. A run a test
// seeds without a state counts as active, as every listed run did before this filter.
func isActiveRun(run jobs.Run) bool {
	if run.State == nil {
		return true
	}
	switch run.State.LifeCycleState {
	case jobs.RunLifeCycleStateTerminated, jobs.RunLifeCycleStateSkipped, jobs.RunLifeCycleStateInternalError:
		return false
	case jobs.RunLifeCycleStateBlocked, jobs.RunLifeCycleStatePending, jobs.RunLifeCycleStateQueued,
		jobs.RunLifeCycleStateRunning, jobs.RunLifeCycleStateTerminating, jobs.RunLifeCycleStateWaitingForRetry:
		return true
	}
	return true
}

func (s *FakeWorkspace) JobsGetRun(req Request) Response {
	runId := req.URL.Query().Get("run_id")
	runIdInt, err := strconv.ParseInt(runId, 10, 64)
	if err != nil {
		return Response{
			StatusCode: 400,
			Body:       fmt.Sprintf("Failed to parse run id: %s: %v", err, runId),
		}
	}

	defer s.LockUnlock()()

	run, ok := s.JobRuns[runIdInt]
	if !ok {
		return Response{StatusCode: 404}
	}

	// Simulate cloud behavior: first poll returns RUNNING, next the terminal state.
	if run.State.LifeCycleState == jobs.RunLifeCycleStateRunning {
		// Transition stored state to TERMINATED for the next poll.
		terminateRun(&run)
		s.JobRuns[runIdInt] = run

		// Return RUNNING for this poll (before the transition).
		runResp := run
		runResp.State = &jobs.RunState{
			LifeCycleState: jobs.RunLifeCycleStateRunning,
		}
		return Response{Body: s.runBody(runResp)}
	}

	return Response{Body: s.runBody(run)}
}

// runWithPools is a run as runs/get returns it. jobs.Run and jobs.RunTask marshal through the SDK,
// which drops compute.accelerator_pool_id, so the pools are added to the encoded JSON here.
type runWithPools struct {
	run jobs.Run
	// pools is the accelerator pool of each task in run.Tasks, by index.
	pools []string
}

func (r runWithPools) MarshalJSON() ([]byte, error) {
	body, err := json.Marshal(r.run)
	if err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil {
		return nil, err
	}
	if _, ok := fields["tasks"]; !ok {
		return body, nil
	}
	var tasks []map[string]json.RawMessage
	if err := json.Unmarshal(fields["tasks"], &tasks); err != nil {
		return nil, err
	}
	for i, pool := range r.pools {
		if pool == "" {
			continue
		}
		compute := map[string]json.RawMessage{}
		if existing, ok := tasks[i]["compute"]; ok {
			if err := json.Unmarshal(existing, &compute); err != nil {
				return nil, err
			}
		}
		if compute["accelerator_pool_id"], err = json.Marshal(pool); err != nil {
			return nil, err
		}
		if tasks[i]["compute"], err = json.Marshal(compute); err != nil {
			return nil, err
		}
	}
	fields["tasks"], err = json.Marshal(tasks)
	if err != nil {
		return nil, err
	}
	return json.Marshal(fields)
}

// runBody returns the body for runs/get: run itself unless a task was submitted with a pool. The
// pools are snapshotted here, since the body is encoded after the workspace lock is released.
// Callers must hold the workspace lock.
func (s *FakeWorkspace) runBody(run jobs.Run) any {
	pools := make([]string, len(run.Tasks))
	hasPool := false
	for i, t := range run.Tasks {
		pools[i] = s.taskPools[t.RunId]
		hasPool = hasPool || pools[i] != ""
	}
	if !hasPool {
		return run
	}
	return runWithPools{run: run, pools: pools}
}

// JobsCancelRun settles a run that is still going. The real API cancels
// asynchronously; the caller polls runs/get either way.
func (s *FakeWorkspace) JobsCancelRun(req Request) Response {
	var request jobs.CancelRun
	if err := json.Unmarshal(req.Body, &request); err != nil {
		return Response{
			StatusCode: 400,
			Body:       fmt.Sprintf("request parsing error: %s", err),
		}
	}

	defer s.LockUnlock()()

	run, ok := s.JobRuns[request.RunId]
	if !ok {
		return Response{StatusCode: 404}
	}
	s.cancelRun(run)
	return Response{}
}

// JobsCancelAllRuns cancels the active runs of a job, and with all_queued_runs the queued runs
// of every job, which the fake never has.
func (s *FakeWorkspace) JobsCancelAllRuns(req Request) Response {
	var request jobs.CancelAllRuns
	if err := json.Unmarshal(req.Body, &request); err != nil {
		return Response{
			StatusCode: 400,
			Body:       fmt.Sprintf("request parsing error: %s", err),
		}
	}

	defer s.LockUnlock()()

	if request.JobId == 0 {
		return Response{}
	}
	if _, ok := s.Jobs[request.JobId]; !ok {
		return Response{
			StatusCode: 404,
			Body:       map[string]string{"message": fmt.Sprintf("Job %d does not exist.", request.JobId)},
		}
	}
	for _, run := range s.JobRuns {
		if run.JobId == request.JobId {
			s.cancelRun(run)
		}
	}
	return Response{}
}

// cancelRun cancels a running run; a run that already finished keeps the outcome it reached.
// Callers must hold the workspace lock.
func (s *FakeWorkspace) cancelRun(run jobs.Run) {
	if run.State.LifeCycleState != jobs.RunLifeCycleStateRunning {
		return
	}
	run.State = &jobs.RunState{
		LifeCycleState: jobs.RunLifeCycleStateTerminated,
		ResultState:    jobs.RunResultStateCanceled,
	}
	s.JobRuns[run.RunId] = run
}

func (s *FakeWorkspace) JobsDeleteRun(req Request) Response {
	var request jobs.DeleteRun
	if err := json.Unmarshal(req.Body, &request); err != nil {
		return Response{
			StatusCode: 400,
			Body:       fmt.Sprintf("request parsing error: %s", err),
		}
	}
	return MapDelete(s, s.JobRuns, request.RunId)
}

func (s *FakeWorkspace) JobsGetRunOutput(req Request) Response {
	runId := req.URL.Query().Get("run_id")
	runIdInt, err := strconv.ParseInt(runId, 10, 64)
	if err != nil {
		return Response{
			StatusCode: 400,
			Body:       fmt.Sprintf("Failed to parse run id: %s: %v", err, runId),
		}
	}

	defer s.LockUnlock()()

	// First check if output exists directly for this run ID
	output, ok := s.JobRunOutputs[runIdInt]
	if ok {
		return Response{Body: output}
	}

	// If not, check if this is a job run ID with tasks
	jobRun, ok := s.JobRuns[runIdInt]
	if ok && len(jobRun.Tasks) > 0 {
		// For single-task jobs, return the task's output
		taskRunId := jobRun.Tasks[0].RunId
		if taskOutput, ok := s.JobRunOutputs[taskRunId]; ok {
			return Response{Body: taskOutput}
		}
	}

	return Response{Body: jobs.RunOutput{}}
}

// JobsExportRun exports the task run of a notebook task as one NOTEBOOK view named after
// the notebook, for views_to_export CODE, the default, and ALL. It exports no content,
// since the fake renders no notebook HTML, and no DASHBOARD view, since it keeps no
// notebook dashboards. The run of a single-task job exports its task's run, since the API
// asks for the task's run ID only for a multi-task job's run. A multi-task job's run is not
// a task run, so it is not found, and the run of another kind of task is rejected, since
// the Jobs API exports only notebook task runs. These two errors, the export of a
// single-task job's run and the empty DASHBOARDS export weren't measured on a workspace.
func (s *FakeWorkspace) JobsExportRun(req Request) Response {
	query := req.URL.Query()
	runId := query.Get("run_id")
	runIdInt, err := strconv.ParseInt(runId, 10, 64)
	if err != nil {
		return Response{
			StatusCode: 400,
			Body:       fmt.Sprintf("Failed to parse run id: %s: %v", err, runId),
		}
	}

	defer s.LockUnlock()()

	if jobRun, ok := s.JobRuns[runIdInt]; ok && len(jobRun.Tasks) == 1 {
		runIdInt = jobRun.Tasks[0].RunId
	}
	if !s.isTaskRun(runIdInt) {
		return Response{StatusCode: 404}
	}
	notebookPath, ok := s.JobTaskRunNotebooks[runIdInt]
	if !ok {
		return apiError(400, "INVALID_PARAMETER_VALUE",
			"Only notebook task runs can be exported.")
	}
	var output jobs.ExportRunOutput
	if jobs.ViewsToExport(query.Get("views_to_export")) != jobs.ViewsToExportDashboards {
		output.Views = []jobs.ViewItem{{
			Name: path.Base(notebookPath),
			Type: jobs.ViewTypeNotebook,
		}}
	}
	return Response{Body: output}
}

// isTaskRun reports whether runId is the run of a task of a stored run. Callers must hold
// the workspace lock.
func (s *FakeWorkspace) isTaskRun(runId int64) bool {
	for _, run := range s.JobRuns {
		if slices.ContainsFunc(run.Tasks, func(taskRun jobs.RunTask) bool { return taskRun.RunId == runId }) {
			return true
		}
	}
	return false
}

// recordTaskRunNotebook records the notebook that a task run of a notebook task runs in
// JobTaskRunNotebooks, so a later change to its job doesn't change what the run exports.
// Callers must hold the workspace lock.
func (s *FakeWorkspace) recordTaskRunNotebook(taskRunId int64, notebookTask *jobs.NotebookTask) {
	if notebookTask != nil {
		s.JobTaskRunNotebooks[taskRunId] = notebookTask.NotebookPath
	}
}

func setSourceIfNotSet(job jobs.Job) jobs.Job {
	if job.Settings != nil {
		source := "WORKSPACE"
		if job.Settings.GitSource != nil {
			source = "GIT"
		}
		for _, task := range job.Settings.Tasks {
			if task.NotebookTask != nil {
				if task.NotebookTask.Source == "" {
					task.NotebookTask.Source = jobs.Source(source)
				}
				if task.DbtTask != nil {
					if task.DbtTask.Source == "" {
						task.DbtTask.Source = jobs.Source(source)
					}
				}
				if task.SparkPythonTask != nil {
					if task.SparkPythonTask.Source == "" {
						task.SparkPythonTask.Source = jobs.Source(source)
					}
				}
			}
		}
	}
	return job
}

// preprocessNotebook converts a Databricks notebook to executable Python by:
// - Removing %python magic commands
// - Extracting wheel paths from %pip install commands
// - Removing %pip commands (wheels will be installed via uv)
// - Running a %sh cell's lines with bash
// - Mocking dbutils functions
func (s *FakeWorkspace) preprocessNotebook(notebook string, params map[string]string) (string, []string) {
	var whlPaths []string
	var result []string

	// Import dbutils mock
	result = append(result, "# Import dbutils mock for local execution")
	result = append(result, "from dbutils import DBUtils")
	if pythonParams, ok := params["__python_params"]; ok {
		result = append(result, fmt.Sprintf("dbutils = DBUtils({'__python_params': %q})", pythonParams))
	} else {
		result = append(result, "dbutils = DBUtils()")
	}
	result = append(result, "")

	// The lines of the %sh cell being read, if any.
	var shell []string
	inShell := false
	endShell := func() {
		if inShell {
			result = append(result, fmt.Sprintf("__import__('subprocess').run(['bash', '-c', %q], check=True)", strings.Join(shell, "\n")))
		}
		shell, inShell = nil, false
	}

	lines := strings.SplitSeq(notebook, "\n")
	for line := range lines {
		trimmed := strings.TrimSpace(line)

		if trimmed == "# COMMAND ----------" {
			endShell()
		}
		if inShell {
			shell = append(shell, line)
			continue
		}
		if trimmed == "%sh" {
			inShell = true
			continue
		}

		// Skip %python magic commands
		if trimmed == "%python" {
			continue
		}

		// Extract wheel path from %pip install and skip the line
		if strings.HasPrefix(trimmed, "%pip install") {
			// Extract path from "%pip install --force-reinstall /path/to/wheel.whl"
			parts := strings.Fields(trimmed)
			for i, part := range parts {
				if strings.HasSuffix(part, ".whl") {
					whlPaths = append(whlPaths, part)
					continue
				}
				// Handle case where path is in next field
				if (part == "--force-reinstall" || part == "-U") && i+1 < len(parts) {
					if strings.HasSuffix(parts[i+1], ".whl") {
						whlPaths = append(whlPaths, parts[i+1])
						break
					}
				}
			}
			continue
		}

		// dbutils is now mocked at the beginning, so no need to replace calls

		result = append(result, line)
	}
	endShell()

	return strings.Join(result, "\n"), whlPaths
}
