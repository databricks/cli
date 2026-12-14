package dresources

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/utils"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/marshal"
	"github.com/databricks/databricks-sdk-go/service/jobs"
)

// JobRemote is the return type for DoRead. It embeds JobSettings so that all
// paths in StateType are valid paths in RemoteType.
type JobRemote struct {
	jobs.JobSettings

	// Remote-specific fields from jobs.Job
	CreatedTime             int64                   `json:"created_time,omitempty"`
	CreatorUserName         string                  `json:"creator_user_name,omitempty"`
	EffectiveBudgetPolicyId string                  `json:"effective_budget_policy_id,omitempty"`
	EffectiveUsagePolicyId  string                  `json:"effective_usage_policy_id,omitempty"`
	JobId                   int64                   `json:"job_id,omitempty"`
	RunAsUserName           string                  `json:"run_as_user_name,omitempty"`
	TriggerDetails          []jobs.TriggerDetails   `json:"trigger_details,omitempty"`
	TriggerState            *jobs.TriggerStateProto `json:"trigger_state,omitempty"`
}

// Custom marshaler needed because embedded JobSettings has its own MarshalJSON
// which would otherwise take over and ignore the additional fields.
func (s *JobRemote) UnmarshalJSON(b []byte) error {
	return marshal.Unmarshal(b, s)
}

func (s JobRemote) MarshalJSON() ([]byte, error) {
	return marshal.Marshal(s)
}

type ResourceJob struct {
	client *databricks.WorkspaceClient
}

func (*ResourceJob) New(client *databricks.WorkspaceClient) *ResourceJob {
	return &ResourceJob{
		client: client,
	}
}

func (*ResourceJob) PrepareState(input *resources.Job) *jobs.JobSettings {
	return &input.JobSettings
}

func (*ResourceJob) RemapState(remote *JobRemote) *jobs.JobSettings {
	return &remote.JobSettings
}

func getTaskKey(x jobs.Task) (string, string) {
	return "task_key", x.TaskKey
}

func getParameterName(x jobs.JobParameterDefinition) (string, string) {
	return "name", x.Name
}

func getJobClusterKey(x jobs.JobCluster) (string, string) {
	return "job_cluster_key", x.JobClusterKey
}

func getEnvironmentKey(x jobs.JobEnvironment) (string, string) {
	return "environment_key", x.EnvironmentKey
}

func getDependsOnTaskKey(x jobs.TaskDependency) (string, string) {
	return "task_key", x.TaskKey
}

func getWebhookKey(x jobs.Webhook) (string, string) {
	return "id", x.Id
}

// The Jobs API returns webhook_notifications.on_* in an arbitrary order, so
// diff them by id to avoid a phantom diff that never converges.
var webhookNotificationEvents = []string{
	"on_start",
	"on_success",
	"on_failure",
	"on_duration_warning_threshold_exceeded",
	"on_streaming_backlog_exceeded",
}

// webhook_notifications appears at the job, task, and for_each task levels.
var webhookNotificationParents = []string{
	"webhook_notifications",
	"tasks[*].webhook_notifications",
	"tasks[*].for_each_task.task.webhook_notifications",
}

func (*ResourceJob) KeyedSlices() map[string]any {
	result := map[string]any{
		"tasks":                                  getTaskKey,
		"parameters":                             getParameterName,
		"job_clusters":                           getJobClusterKey,
		"environments":                           getEnvironmentKey,
		"tasks[*].depends_on":                    getDependsOnTaskKey,
		"tasks[*].for_each_task.task.depends_on": getDependsOnTaskKey,
	}
	for _, parent := range webhookNotificationParents {
		for _, event := range webhookNotificationEvents {
			result[parent+"."+event] = getWebhookKey
		}
	}
	return result
}

func (r *ResourceJob) DoRead(ctx context.Context, id string) (*JobRemote, error) {
	idInt, err := parseJobID(id)
	if err != nil {
		return nil, err
	}
	// GetByJobId only fetches the first page (100 tasks). Jobs.Get handles
	// pagination and returns the complete job with all tasks merged.
	job, err := r.client.Jobs.Get(ctx, jobs.GetJobRequest{
		JobId:               idInt,
		PageToken:           "",
		IncludeTriggerState: false,
		ForceSendFields:     nil,
	})
	if err != nil {
		return nil, err
	}
	return makeJobRemote(job), nil
}

func makeJobRemote(job *jobs.Job) *JobRemote {
	var settings jobs.JobSettings
	if job.Settings != nil {
		settings = *job.Settings
	}
	return &JobRemote{
		JobSettings:             settings,
		CreatedTime:             job.CreatedTime,
		CreatorUserName:         job.CreatorUserName,
		EffectiveBudgetPolicyId: job.EffectiveBudgetPolicyId,
		EffectiveUsagePolicyId:  job.EffectiveUsagePolicyId,
		JobId:                   job.JobId,
		RunAsUserName:           job.RunAsUserName,
		TriggerDetails:          job.TriggerDetails,
		TriggerState:            job.TriggerState,
	}
}

func (r *ResourceJob) DoCreate(ctx context.Context, config *jobs.JobSettings) (string, *JobRemote, error) {
	request, err := makeCreateJob(*config)
	if err != nil {
		return "", nil, err
	}
	create := func(ctx context.Context) (*jobs.CreateResponse, error) {
		return r.client.Jobs.Create(ctx, request)
	}
	response, err := create(ctx)
	if err != nil {
		stamp := jobStamp(config)
		if !canRecoverByStamp(ctx, "jobs", config.Name, stamp) {
			return "", nil, err
		}
		response, err = recoverStampedCreate(ctx, createRecovery[jobs.CreateResponse, *jobs.CreateResponse]{
			name:  fmt.Sprintf("job %q", config.Name),
			start: time.Time{},
			get: func(ctx context.Context) (*jobs.CreateResponse, error) {
				return r.findStampedJob(ctx, config.Name, stamp)
			},
			createTime:      nil,
			createdByCaller: nil,
			// Job names are not unique, so a repeated create request is never rejected.
			alreadyExists: func(error) bool { return false },
			use:           useFound[jobs.CreateResponse],
			create:        repeatCreate(create),
		}, true, err)
		if err != nil {
			return "", nil, err
		}
	}
	return strconv.FormatInt(response.JobId, 10), nil, nil
}

func jobStamp(settings *jobs.JobSettings) deploymentStamp {
	if settings.Deployment == nil {
		return deploymentStamp{deploymentID: "", versionID: ""}
	}
	return deploymentStamp{deploymentID: settings.Deployment.DeploymentId, versionID: settings.Deployment.VersionId}
}

// findStampedJob returns the id of the job named name that carries stamp. A listed job whose
// settings include the deployment is matched from the list; others are read, since the list
// response may leave settings out.
func (r *ResourceJob) findStampedJob(ctx context.Context, name string, stamp deploymentStamp) (*jobs.CreateResponse, error) {
	listed, err := r.client.Jobs.ListAll(ctx, jobs.ListJobsRequest{
		Name:            name,
		ExpandTasks:     false,
		Limit:           0,
		Offset:          0,
		PageToken:       "",
		ForceSendFields: nil,
	})
	if err != nil {
		return nil, err
	}
	type candidate struct {
		id    int64
		stamp deploymentStamp
	}
	var candidates []*candidate
	for _, base := range listed {
		settings := base.Settings
		if settings == nil || settings.Deployment == nil {
			job, err := r.client.Jobs.GetByJobId(ctx, base.JobId)
			if apierr.IsMissing(err) {
				continue
			}
			if err != nil {
				return nil, err
			}
			settings = job.Settings
		}
		// The name filter is case insensitive.
		if settings != nil && settings.Name == name {
			candidates = append(candidates, &candidate{id: base.JobId, stamp: jobStamp(settings)})
		}
	}
	found, err := findStamped(candidates, func(c *candidate) deploymentStamp { return c.stamp }, stamp)
	if err != nil {
		return nil, err
	}
	return &jobs.CreateResponse{JobId: found.id, ForceSendFields: nil}, nil
}

func (r *ResourceJob) DoUpdate(ctx context.Context, id string, config *jobs.JobSettings, _ *PlanEntry) (*JobRemote, error) {
	request, err := makeResetJob(*config, id)
	if err != nil {
		return nil, err
	}
	return nil, r.client.Jobs.Reset(ctx, request)
}

func (r *ResourceJob) DoDelete(ctx context.Context, id string, _ *jobs.JobSettings) error {
	idInt, err := parseJobID(id)
	if err != nil {
		return err
	}
	return r.client.Jobs.DeleteByJobId(ctx, idInt)
}

// OverrideChangeDesc keeps attaching a deployment_id from causing an update; see
// skipDeploymentIDAttach.
func (*ResourceJob) OverrideChangeDesc(_ context.Context, path *structpath.PathNode, change *ChangeDesc, _ *JobRemote) error {
	skipDeploymentIDAttach(path, change)
	return nil
}

// skipDeploymentIDAttach skips setting deployment.deployment_id on a job or pipeline whose remote
// has none. A first deploy that records history has no deployment_id at plan time, so resources
// it does not otherwise change stay without one, and the next plan would show an update with no
// change to the config. Like version_id, the id is sent with the next update made for another
// reason. The saved state is not consulted: a state-only update (pipeline cascade_on_destroy)
// saves the id without sending it. Changing an id the remote already has still shows as an update.
func skipDeploymentIDAttach(path *structpath.PathNode, change *ChangeDesc) {
	if path.String() != "deployment.deployment_id" || change.Action != deployplan.Update {
		return
	}
	if isEmptyString(change.Remote) {
		change.Action = deployplan.Skip
		change.Reason = deployplan.ReasonAuto
	}
}

func isEmptyString(v any) bool {
	return v == nil || v == ""
}

func makeCreateJob(config jobs.JobSettings) (jobs.CreateJob, error) {
	// Note, exhaustruct linter validates that all off CreateJob fields are initialized.
	// We don't have linter that validates that all of config fields are used.
	result := jobs.CreateJob{
		AccessControlList:    nil, // Not supported by DABs
		BudgetPolicyId:       config.BudgetPolicyId,
		Continuous:           config.Continuous,
		Deployment:           config.Deployment,
		Description:          config.Description,
		DurationTarget:       config.DurationTarget,
		EditMode:             config.EditMode,
		EmailNotifications:   config.EmailNotifications,
		EnvironmentVariables: config.EnvironmentVariables,
		Environments:         config.Environments,
		Format:               config.Format,
		GitSource:            config.GitSource,
		Health:               config.Health,
		JobClusters:          config.JobClusters,
		MaxConcurrentRuns:    config.MaxConcurrentRuns,
		Name:                 config.Name,
		NotificationSettings: config.NotificationSettings,
		Parameters:           config.Parameters,
		ParentPath:           config.ParentPath,
		PerformanceTarget:    config.PerformanceTarget,
		Queue:                config.Queue,
		RunAs:                config.RunAs,
		Schedule:             config.Schedule,
		Tags:                 config.Tags,
		Tasks:                config.Tasks,
		TimeoutSeconds:       config.TimeoutSeconds,
		Trigger:              config.Trigger,
		Triggers:             config.Triggers,
		UsagePolicyId:        config.UsagePolicyId,
		WebhookNotifications: config.WebhookNotifications,
		ForceSendFields:      utils.FilterFields[jobs.CreateJob](config.ForceSendFields, "AccessControlList"),
	}

	return result, nil
}

func makeResetJob(config jobs.JobSettings, id string) (jobs.ResetJob, error) {
	idInt, err := parseJobID(id)
	if err != nil {
		return jobs.ResetJob{}, err
	}
	result := jobs.ResetJob{
		JobId:       idInt,
		NewSettings: config,
	}
	return result, err
}

func parseJobID(id string) (int64, error) {
	result, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("internal error: job id is not integer: %q: %w", id, err)
	}
	return result, nil
}
