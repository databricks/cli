package dresources

import (
	"context"
	"strings"
	"time"

	"github.com/databricks/cli/bundle/config/resources"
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

// DoCreate can recover a lost response only when the bundle chooses the ID.
func (r *ResourceZeroOpsAgent) DoCreate(ctx context.Context, config *resources.ZeroOpsAgentConfig) (string, *resources.ZeroOpsAgentConfig, error) {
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
	body := config.ZeroOpsAgent
	// The API rejects resending run_as.user_name when it differs from the caller,
	// so omit run_as from the update mask unless it changes.
	if entry.Changes.HasChange(zeroOpsRunAsPath) {
		paths = append(paths, "run_as")
	} else {
		body.RunAs = nil
	}

	agent, err := r.client.ZeroOps.UpdateZeroOpsAgent(ctx, zeroops.UpdateZeroOpsAgentRequest{
		Name:         resources.ZeroOpsAgentNamePrefix + id,
		UpdateMask:   fieldmask.FieldMask{Paths: paths},
		ZeroOpsAgent: body,
	})
	if err != nil {
		return nil, err
	}
	return responseToZeroOpsAgentConfig(agent), nil
}

// DoDelete also permanently removes the insights the agent has produced.
func (r *ResourceZeroOpsAgent) DoDelete(ctx context.Context, id string, _ *resources.ZeroOpsAgentConfig) error {
	return r.client.ZeroOps.DeleteZeroOpsAgent(ctx, zeroops.DeleteZeroOpsAgentRequest{
		Name: resources.ZeroOpsAgentNamePrefix + id,
	})
}
