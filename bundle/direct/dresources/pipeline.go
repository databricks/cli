package dresources

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/cli/libs/structs/structdiff"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/utils"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/marshal"
	"github.com/databricks/databricks-sdk-go/service/pipelines"
)

// PipelineState is the state type for Pipeline resources. It extends CreatePipeline with
// the CascadeOnDestroy field, a delete-time setting that is not part of the pipeline spec
type PipelineState struct {
	pipelines.CreatePipeline

	// CascadeOnDestroy controls whether deleting the pipeline also deletes its datasets (MVs,
	// STs, Views). Nil means the server default (cascade) applies. Read from persisted state at
	// delete time; never sent on create/update.
	CascadeOnDestroy *bool `json:"cascade_on_destroy,omitempty"`
}

func (s *PipelineState) UnmarshalJSON(b []byte) error {
	return marshal.Unmarshal(b, s)
}

func (s PipelineState) MarshalJSON() ([]byte, error) {
	return marshal.Marshal(s)
}

// PipelineRemote is the return type for DoRead. It embeds CreatePipeline so that all
// paths in StateType are valid paths in RemoteType.
// Note that cascade_on_destroy is intentionally absent: it is a delete-time-only setting
// that the GET response never returns, so the engine suppresses its drift automatically
type PipelineRemote struct {
	pipelines.CreatePipeline

	// Remote-specific fields from pipelines.GetPipelineResponse
	Cause                        string                              `json:"cause,omitempty"`
	ClusterId                    string                              `json:"cluster_id,omitempty"`
	CreatorUserName              string                              `json:"creator_user_name,omitempty"`
	EffectiveBudgetPolicyId      string                              `json:"effective_budget_policy_id,omitempty"`
	EffectivePublishingMode      pipelines.PublishingMode            `json:"effective_publishing_mode,omitempty"`
	EffectiveServerlessComputeId string                              `json:"effective_serverless_compute_id,omitempty"`
	Health                       pipelines.GetPipelineResponseHealth `json:"health,omitempty"`
	LastModified                 int64                               `json:"last_modified,omitempty"`
	LatestUpdates                []pipelines.UpdateStateInfo         `json:"latest_updates,omitempty"`
	PipelineId                   string                              `json:"pipeline_id,omitempty"`
	RunAsUserName                string                              `json:"run_as_user_name,omitempty"`
	State                        pipelines.PipelineState             `json:"state,omitempty"`
}

// Custom marshaler needed because embedded CreatePipeline has its own MarshalJSON
// which would otherwise take over and ignore the additional fields.
func (s *PipelineRemote) UnmarshalJSON(b []byte) error {
	return marshal.Unmarshal(b, s)
}

func (s PipelineRemote) MarshalJSON() ([]byte, error) {
	return marshal.Marshal(s)
}

type ResourcePipeline struct {
	client *databricks.WorkspaceClient
}

func (*ResourcePipeline) New(client *databricks.WorkspaceClient) *ResourcePipeline {
	return &ResourcePipeline{
		client: client,
	}
}

func (*ResourcePipeline) PrepareState(input *resources.Pipeline) *PipelineState {
	return &PipelineState{
		CreatePipeline:   input.CreatePipeline,
		CascadeOnDestroy: input.CascadeOnDestroy,
	}
}

func (*ResourcePipeline) RemapState(remote *PipelineRemote) *PipelineState {
	return &PipelineState{
		CreatePipeline: remote.CreatePipeline,
		// cascade_on_destroy is input-only and absent from PipelineRemote, so it stays nil here.
		CascadeOnDestroy: nil,
	}
}

func (r *ResourcePipeline) DoRead(ctx context.Context, id string) (*PipelineRemote, error) {
	resp, err := r.client.Pipelines.GetByPipelineId(ctx, id)
	if err != nil {
		return nil, err
	}
	return makePipelineRemote(resp), nil
}

func makePipelineRemote(p *pipelines.GetPipelineResponse) *PipelineRemote {
	var createPipeline pipelines.CreatePipeline
	if p.Spec != nil {
		spec := p.Spec
		createPipeline = pipelines.CreatePipeline{
			// Note: AllowDuplicateNames and DryRun are not in PipelineSpec,
			// they are request-only fields, so they stay at their zero values.
			AllowDuplicateNames: false,
			BudgetPolicyId:      spec.BudgetPolicyId,
			Catalog:             spec.Catalog,
			Channel:             spec.Channel,
			Clusters:            spec.Clusters,
			Configuration:       spec.Configuration,
			Continuous:          spec.Continuous, //nolint:staticcheck // SA1019: pipeline continuous is deprecated in the SDK but remains a supported bundle config field
			Deployment:          spec.Deployment,
			Development:         spec.Development, //nolint:staticcheck // SA1019: pipeline development is deprecated in the SDK but remains a supported bundle config field
			DryRun:              false,
			Edition:             spec.Edition,
			Environment:         spec.Environment,
			EventLog:            spec.EventLog,
			Filters:             spec.Filters,
			GatewayDefinition:   spec.GatewayDefinition,
			Id:                  spec.Id,
			IngestionDefinition: spec.IngestionDefinition,
			Libraries:           spec.Libraries,
			Name:                spec.Name,
			Notifications:       spec.Notifications,
			Parameters:          p.Parameters,
			ParentPath:          spec.ParentPath,
			Photon:              spec.Photon,
			RestartWindow:       spec.RestartWindow,
			RootPath:            spec.RootPath,
			RunAs:               p.RunAs,
			Schema:              spec.Schema,
			Serverless:          spec.Serverless,
			ServerlessComputeId: spec.ServerlessComputeId,
			Storage:             spec.Storage,
			Tags:                spec.Tags,
			Target:              spec.Target,
			Testing:             spec.Testing,
			Trigger:             spec.Trigger,
			UsagePolicyId:       spec.UsagePolicyId,
			ForceSendFields:     utils.FilterFields[pipelines.CreatePipeline](spec.ForceSendFields, "AllowDuplicateNames", "DryRun", "Parameters", "RunAs"),
		}
	}
	return &PipelineRemote{
		CreatePipeline:               createPipeline,
		Cause:                        p.Cause,
		ClusterId:                    p.ClusterId,
		CreatorUserName:              p.CreatorUserName,
		EffectiveBudgetPolicyId:      p.EffectiveBudgetPolicyId,
		EffectivePublishingMode:      p.EffectivePublishingMode,
		EffectiveServerlessComputeId: p.EffectiveServerlessComputeId,
		Health:                       p.Health,
		LastModified:                 p.LastModified,
		LatestUpdates:                p.LatestUpdates,
		PipelineId:                   p.PipelineId,
		RunAsUserName:                p.RunAsUserName,
		State:                        p.State,
	}
}

func (r *ResourcePipeline) DoCreate(ctx context.Context, config *PipelineState) (string, *PipelineRemote, error) {
	create := func(ctx context.Context) (*pipelines.CreatePipelineResponse, error) {
		return r.client.Pipelines.Create(ctx, config.CreatePipeline)
	}
	response, err := create(ctx)
	if err != nil {
		stamp := pipelineStamp(config.Deployment)
		filter, ok := pipelineNameFilter(config.Name)
		if !ok || !canRecoverByStamp(ctx, "pipelines", config.Name, stamp) {
			return "", nil, err
		}
		response, err = recoverStampedCreate(ctx, createRecovery[pipelines.CreatePipelineResponse, *pipelines.CreatePipelineResponse]{
			name:  fmt.Sprintf("pipeline %q", config.Name),
			start: time.Time{},
			get: func(ctx context.Context) (*pipelines.CreatePipelineResponse, error) {
				return r.findStampedPipeline(ctx, config.Name, filter, stamp)
			},
			createTime:      nil,
			createdByCaller: nil,
			// Unless allow_duplicate_names is set, a repeated request is rejected when the first one
			// created the pipeline after the lookup missed it; the next lookup then finds it.
			alreadyExists: isPipelineNameTaken,
			use:           useFound[pipelines.CreatePipelineResponse],
			create:        repeatCreate(create),
		}, pipelineMaxRepeats(config), err)
		if err != nil {
			return "", nil, err
		}
	}
	return response.PipelineId, nil, nil
}

func pipelineStamp(deployment *pipelines.PipelineDeployment) deploymentStamp {
	if deployment == nil {
		return deploymentStamp{deploymentID: "", versionID: ""}
	}
	return deploymentStamp{deploymentID: deployment.DeploymentId, versionID: deployment.VersionId}
}

// pipelineMaxRepeats caps the repeated create requests of recovery. With allow_duplicate_names, a
// repeat after a lookup that missed the pipeline is not rejected but makes a second one, so it is
// repeated once, as a job is.
func pipelineMaxRepeats(config *PipelineState) int {
	if config.AllowDuplicateNames {
		return 1
	}
	return retry.MaxRetries
}

// isPipelineNameTaken reports whether a pipeline create was rejected because another pipeline has
// the name: the Pipelines API answers 409 RESOURCE_CONFLICT, which no other create check uses.
func isPipelineNameTaken(err error) bool {
	apiErr, ok := errors.AsType[*apierr.APIError](err)
	return ok && apiErr.StatusCode == http.StatusConflict && apiErr.ErrorCode == "RESOURCE_CONFLICT"
}

// findStampedPipeline returns the id of the pipeline named name that carries stamp. The list response has
// no deployment, so each pipeline with the name is read.
func (r *ResourcePipeline) findStampedPipeline(ctx context.Context, name, filter string, stamp deploymentStamp) (*pipelines.CreatePipelineResponse, error) {
	listed, err := r.client.Pipelines.ListPipelinesAll(ctx, pipelines.ListPipelinesRequest{
		Filter:          filter,
		MaxResults:      0,
		OrderBy:         nil,
		PageToken:       "",
		ForceSendFields: nil,
	})
	if err != nil {
		return nil, err
	}
	var candidates []*pipelines.GetPipelineResponse
	for _, info := range listed {
		if info.Name != name {
			continue
		}
		pipeline, err := r.client.Pipelines.GetByPipelineId(ctx, info.PipelineId)
		if apierr.IsMissing(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		// The pipeline may have been renamed since it was listed.
		if pipeline.Spec == nil || pipeline.Spec.Name != name {
			continue
		}
		candidates = append(candidates, pipeline)
	}
	found, err := findStamped(candidates, func(p *pipelines.GetPipelineResponse) deploymentStamp {
		if p.Spec == nil {
			return deploymentStamp{deploymentID: "", versionID: ""}
		}
		return pipelineStamp(p.Spec.Deployment)
	}, stamp)
	if err != nil {
		return nil, err
	}
	return &pipelines.CreatePipelineResponse{PipelineId: found.PipelineId, EffectiveSettings: nil, ForceSendFields: nil}, nil
}

func (r *ResourcePipeline) DoUpdate(ctx context.Context, id string, config *PipelineState, entry *PlanEntry) (*PipelineRemote, error) {
	// cascade_on_destroy is a delete-time-only setting with no update API, so a change to it
	// alone must persist to state without a pipeline Update call.
	if !entry.Changes.HasChangeExcept("cascade_on_destroy") {
		return nil, nil
	}

	request := pipelines.EditPipeline{
		AllowDuplicateNames:  config.AllowDuplicateNames,
		BudgetPolicyId:       config.BudgetPolicyId,
		Catalog:              config.Catalog,
		Channel:              config.Channel,
		Clusters:             config.Clusters,
		Configuration:        config.Configuration,
		Continuous:           config.Continuous, //nolint:staticcheck // SA1019: pipeline continuous is deprecated in the SDK but remains a supported bundle config field
		Deployment:           config.Deployment,
		Development:          config.Development, //nolint:staticcheck // SA1019: pipeline development is deprecated in the SDK but remains a supported bundle config field
		Edition:              config.Edition,
		Environment:          config.Environment,
		EventLog:             config.EventLog,
		ExpectedLastModified: 0,
		Filters:              config.Filters,
		GatewayDefinition:    config.GatewayDefinition,
		Id:                   config.Id,
		IngestionDefinition:  config.IngestionDefinition,
		Libraries:            config.Libraries,
		Name:                 config.Name,
		Notifications:        config.Notifications,
		Parameters:           config.Parameters,
		ParentPath:           config.ParentPath,
		Photon:               config.Photon,
		RestartWindow:        config.RestartWindow,
		RootPath:             config.RootPath,
		RunAs:                config.RunAs,
		Schema:               config.Schema,
		Serverless:           config.Serverless,
		ServerlessComputeId:  config.ServerlessComputeId,
		Storage:              config.Storage,
		Tags:                 config.Tags,
		Target:               config.Target,
		Testing:              config.Testing,
		Trigger:              config.Trigger,
		UsagePolicyId:        config.UsagePolicyId,
		PipelineId:           id,
		ForceSendFields:      utils.FilterFields[pipelines.EditPipeline](config.ForceSendFields),
	}

	return nil, r.client.Pipelines.Update(ctx, request)
}

func (r *ResourcePipeline) DoDelete(ctx context.Context, id string, state *PipelineState) error {
	if state.CascadeOnDestroy == nil {
		// No explicit cascade_on_destroy in config: preserve the backend default (cascade).
		return r.client.Pipelines.DeleteByPipelineId(ctx, id)
	}
	return r.client.Pipelines.Delete(ctx, pipelines.DeletePipelineRequest{
		PipelineId: id,
		Cascade:    *state.CascadeOnDestroy,
		Force:      false,
		// Cascade is marshaled as `url:"cascade,omitempty"`, so a false value would be dropped from
		// the query string. We specify `cascade` in ForceSendFields so the SDK send cascade=false explicitly
		ForceSendFields: []string{"Cascade"},
	})
}

// OverrideChangeDesc forces a state-only Update when cascade_on_destroy changes locally.
// The field is absent from PipelineRemote, so unsetting puts us in the scenario where
// old=false, new=nil, remote=nil.
// The problem is that classifier skips the change if remote and new are "empty". There is a bug
// where "false" value for a boolean field is treated as empty. Hence, we set this override.
func (*ResourcePipeline) OverrideChangeDesc(_ context.Context, path *structpath.PathNode, change *ChangeDesc, _ *PipelineRemote) error {
	if path.String() == "cascade_on_destroy" && !structdiff.IsEqual(change.Old, change.New) {
		change.Action = deployplan.Update
	}
	return nil
}

// Note, terraform provider either
// a) reads back state at least once and fails create if state is "failed"
// b) repeatededly reads state until state is "running" (if spec.Contionous is set).
// TODO: investigate if we need to mimic this behavior or can rely on Create status code.
