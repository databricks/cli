package dresources

import (
	"context"
	"strings"
	"time"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/libs/iamutil"
	"github.com/databricks/cli/libs/structs/structdiff"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/common/types/fieldmask"
	"github.com/databricks/databricks-sdk-go/service/zeroops"
)

// ResourceZeroOpsAgent manages Genie ZeroOps Agents.
type ResourceZeroOpsAgent struct {
	client *databricks.WorkspaceClient
}

var zeroOpsRunAsPath = structpath.MustParsePath("run_as")

func (*ResourceZeroOpsAgent) New(client *databricks.WorkspaceClient) *ResourceZeroOpsAgent {
	return &ResourceZeroOpsAgent{client: client}
}

func (*ResourceZeroOpsAgent) PrepareState(input *resources.ZeroOpsAgent) *resources.ZeroOpsAgentConfig {
	input.DisplayName = strings.TrimSpace(input.DisplayName)
	if input.Scope != nil {
		for _, selector := range input.Scope.Include {
			if tag := selector.Tag; tag != nil {
				tag.Key = strings.TrimSpace(tag.Key)
				tag.Value = strings.TrimSpace(tag.Value)
			}
		}
	}
	return &input.ZeroOpsAgentConfig
}

func (r *ResourceZeroOpsAgent) DoRead(ctx context.Context, id string) (*resources.ZeroOpsAgentConfig, error) {
	agent, err := r.client.ZeroOps.GetZeroOpsAgent(ctx, zeroops.GetZeroOpsAgentRequest{
		Name: resources.ZeroOpsAgentNamePrefix + id,
	})
	if err != nil {
		return nil, err
	}
	return responseToZeroOpsAgentConfig(agent), nil
}

func responseToZeroOpsAgentConfig(agent *zeroops.ZeroOpsAgent) *resources.ZeroOpsAgentConfig {
	return &resources.ZeroOpsAgentConfig{
		ZeroOpsAgent:   *agent,
		ZeroOpsAgentId: strings.TrimPrefix(agent.Name, resources.ZeroOpsAgentNamePrefix),
	}
}

// Omitting run_as leaves the existing identity alone. Config sync can still
// import an identity changed in the workspace since the last deployment.
func (*ResourceZeroOpsAgent) OverrideChangeDesc(_ context.Context, path *structpath.PathNode, change *ChangeDesc, _ *resources.ZeroOpsAgentConfig) error {
	if change.Action == deployplan.Update && path.HasPrefix(zeroOpsRunAsPath) && change.New == nil {
		change.Action = deployplan.Skip
		change.Reason = deployplan.ReasonUnmanaged
		if change.Remote != nil && !structdiff.IsEqual(change.Old, change.Remote) {
			change.Reason = deployplan.ReasonRemoteAddition
		}
	}
	return nil
}

// DoCreate can recover a lost response only when the bundle chooses the ID.
func (r *ResourceZeroOpsAgent) DoCreate(ctx context.Context, config *resources.ZeroOpsAgentConfig) (string, *resources.ZeroOpsAgentConfig, error) {
	// The API requires run_as on create. Record it in state so config sync
	// can distinguish the initial deployer from a later workspace edit.
	if config.RunAs.UserName == "" && config.RunAs.ServicePrincipalName == "" {
		user := currentUser(ctx)
		if iamutil.IsServicePrincipalName(user) {
			config.RunAs.ServicePrincipalName = user
		} else {
			config.RunAs.UserName = user
		}
	}

	create := func(ctx context.Context) (*zeroops.ZeroOpsAgent, error) {
		return r.client.ZeroOps.CreateZeroOpsAgent(ctx, zeroops.CreateZeroOpsAgentRequest{
			ZeroOpsAgent:    config.ZeroOpsAgent,
			ZeroOpsAgentId:  config.ZeroOpsAgentId,
			ForceSendFields: nil,
		})
	}
	start := time.Now()
	resp, err := create(ctx)
	if err != nil && config.ZeroOpsAgentId != "" {
		resp, err = recoverCreate(ctx, createRecovery[zeroops.ZeroOpsAgent, *zeroops.ZeroOpsAgent]{
			name:  "ZeroOps agent " + config.ZeroOpsAgentId,
			start: start,
			get: func(ctx context.Context) (*zeroops.ZeroOpsAgent, error) {
				return r.client.ZeroOps.GetZeroOpsAgent(ctx, zeroops.GetZeroOpsAgentRequest{
					Name: resources.ZeroOpsAgentNamePrefix + config.ZeroOpsAgentId,
				})
			},
			createTime:      func(found *zeroops.ZeroOpsAgent) (time.Time, bool) { return sdkTime(found.CreateTime) },
			alreadyExists:   isAlreadyExists,
			createdByCaller: nil,
			use:             useFound[zeroops.ZeroOpsAgent],
			create:          repeatCreate(create),
		}, err)
	}
	if err != nil {
		return "", nil, err
	}
	return strings.TrimPrefix(resp.Name, resources.ZeroOpsAgentNamePrefix), responseToZeroOpsAgentConfig(resp), nil
}

func (r *ResourceZeroOpsAgent) DoUpdate(ctx context.Context, id string, config *resources.ZeroOpsAgentConfig, entry *PlanEntry) (*resources.ZeroOpsAgentConfig, error) {
	paths := []string{"automatic_maintenance", "custom_instructions_path", "description", "display_name", "pause_status", "scope"}
	// The API rejects resending another user's identity even when it hasn't changed.
	if entry.Changes.HasChange(zeroOpsRunAsPath) {
		paths = append(paths, "run_as")
	}
	agent, err := r.client.ZeroOps.UpdateZeroOpsAgent(ctx, zeroops.UpdateZeroOpsAgentRequest{
		Name:         resources.ZeroOpsAgentNamePrefix + id,
		UpdateMask:   fieldmask.FieldMask{Paths: paths},
		ZeroOpsAgent: config.ZeroOpsAgent,
	})
	if err != nil {
		return nil, err
	}
	// Keep the effective identity in state even when the update omitted it.
	config.RunAs = agent.RunAs
	return responseToZeroOpsAgentConfig(agent), nil
}

// DoDelete also permanently removes the insights the agent has produced.
func (r *ResourceZeroOpsAgent) DoDelete(ctx context.Context, id string, _ *resources.ZeroOpsAgentConfig) error {
	return r.client.ZeroOps.DeleteZeroOpsAgent(ctx, zeroops.DeleteZeroOpsAgentRequest{
		Name: resources.ZeroOpsAgentNamePrefix + id,
	})
}
