package dresources

import (
	"context"
	"fmt"
	"strings"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/structs/structdiff"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/common/types/fieldmask"
	"github.com/databricks/databricks-sdk-go/service/genieagents"
)

// ResourceGenieAgent manages Genie Agents (the AI/BI Genie assistant surface).
// It mirrors ResourceGenieSpace, which manages the same backend object through
// the older Genie Spaces API; declaring the same object under both resource
// types is unsupported. Bind of an object created through either surface works,
// since both address it by the same id.
//
// API: https://docs.databricks.com/api/workspace/genieagents
// Terraform: databricks_genie_agent
//
// Identity: the engine tracks the bare genie_agent_id; the API addresses the
// resource by its full name (agents/{genie_agent_id}). genie_agent_id is
// optional on create (server-assigned when omitted) and immutable, so a local
// change recreates.
const genieAgentNamePrefix = "agents/"

type ResourceGenieAgent struct {
	client *databricks.WorkspaceClient
}

func (*ResourceGenieAgent) New(client *databricks.WorkspaceClient) *ResourceGenieAgent {
	return &ResourceGenieAgent{client: client}
}

func (*ResourceGenieAgent) PrepareState(input *resources.GenieAgent) *resources.GenieAgentConfig {
	state := input.GenieAgentConfig
	// Server-derived fields are never user input. Zeroing them keeps local diffs
	// to the authored body; their remote values are read by DoRead.
	// Successful writes persist the deployment etag to detect later remote edits.
	state.Name = ""
	state.Etag = ""
	state.CreateTime = nil
	state.UpdateTime = nil
	state.EffectiveParentPath = ""
	if state.ParentPath != "" {
		state.ParentPath = ensureWorkspacePrefix(state.ParentPath)
	}
	return &state
}

// responseToGenieAgentConfig converts a returned GenieAgent into remote state.
// Browser moves only change effective_parent_path. Preserve an empty echoed
// parent_path so explicitly clearing it stops managing placement.
func responseToGenieAgentConfig(agent *genieagents.GenieAgent) *resources.GenieAgentConfig {
	config := &resources.GenieAgentConfig{
		GenieAgent:   *agent,
		GenieAgentId: strings.TrimPrefix(agent.Name, genieAgentNamePrefix),
	}
	if config.ParentPath != "" && config.EffectiveParentPath != "" {
		config.ParentPath = ensureWorkspacePrefix(config.EffectiveParentPath)
	}
	return config
}

func (resource *ResourceGenieAgent) DoRead(ctx context.Context, id string) (*resources.GenieAgentConfig, error) {
	agent, err := resource.client.GenieAgents.GetGenieAgent(ctx, genieagents.GetGenieAgentRequest{
		Name: genieAgentNamePrefix + id,
	})
	if err != nil {
		return nil, err
	}
	return responseToGenieAgentConfig(agent), nil
}

func (resource *ResourceGenieAgent) DoReadEtag(ctx context.Context, id string) (string, error) {
	agent, err := resource.DoRead(ctx, id)
	if err != nil {
		return "", err
	}
	return RemoteEtag(agent)
}

// DoCreate retries once after creating the default parent folder
// (${workspace.resource_path}), which does not exist on a first deploy.
// ResourceGenieSpace.DoCreate handles the same condition the same way.
func (resource *ResourceGenieAgent) DoCreate(ctx context.Context, config *resources.GenieAgentConfig) (string, *resources.GenieAgentConfig, error) {
	req := genieagents.CreateGenieAgentRequest{
		GenieAgent:      config.GenieAgent,
		GenieAgentId:    config.GenieAgentId,
		ForceSendFields: nil,
	}

	resp, err := resource.client.GenieAgents.CreateGenieAgent(ctx, req)
	if err != nil && isMissingGenieParentPathError(err) {
		err = resource.client.Workspace.MkdirsByPath(ctx, config.ParentPath)
		if err != nil {
			return "", nil, fmt.Errorf("failed to create parent directory: %w", err)
		}
		resp, err = resource.client.GenieAgents.CreateGenieAgent(ctx, req)
	}
	if err != nil {
		return "", nil, err
	}

	// Remember the deployed definition, not a later plan's GET.
	config.Etag = resp.Etag
	return strings.TrimPrefix(resp.Name, genieAgentNamePrefix), responseToGenieAgentConfig(resp), nil
}

// DoUpdate sends update_mask "*": the API documents that the wildcard replaces
// every updatable field (display_name, description, warehouse_id, definition,
// parent_path), taking each field's value from the body even when unset there,
// so removing a field from config clears it. definition is replaced as a whole;
// paths within it are not supported.
//
// The etag is the one from the remote read the plan was built on, so the update
// fails if the definition was edited after planning instead of overwriting it.
// Metadata edits do not change the etag, so they never trigger this. Drift is
// otherwise detected on read by comparing the full config against the GET response.
func (resource *ResourceGenieAgent) DoUpdate(ctx context.Context, id string, config *resources.GenieAgentConfig, planEntry *PlanEntry) (*resources.GenieAgentConfig, error) {
	plannedEtag, err := RemoteEtag(planEntry.RemoteState)
	if err != nil {
		return nil, fmt.Errorf("cannot update Genie Agent without a planned etag: %w", err)
	}

	resp, err := resource.client.GenieAgents.UpdateGenieAgent(ctx, genieagents.UpdateGenieAgentRequest{
		GenieAgent:      config.GenieAgent,
		Name:            genieAgentNamePrefix + id,
		UpdateMask:      fieldmask.FieldMask{Paths: []string{"*"}},
		Etag:            plannedEtag,
		ForceSendFields: nil,
	})
	if err != nil {
		var recovered bool
		resp, recovered = recoverEtagWrite(ctx, plannedEtag, err, func(ctx context.Context) (*genieagents.GenieAgent, error) {
			return resource.client.GenieAgents.GetGenieAgent(ctx, genieagents.GetGenieAgentRequest{Name: genieAgentNamePrefix + id})
		}, func(remote *genieagents.GenieAgent) bool {
			return genieAgentUpdateMatches(remote, config)
		}, func(remote *genieagents.GenieAgent) bool {
			// The etag covers only the definition, and a read can show a new
			// definition before the metadata written with it.
			return structdiff.IsEqual(responseToGenieAgentConfig(remote).Definition, config.Definition)
		})
		if !recovered {
			return nil, etagUpdateError(err)
		}
	}
	// Remember the deployed definition, not a later plan's GET.
	config.Etag = resp.Etag
	return responseToGenieAgentConfig(resp), nil
}

func genieAgentUpdateMatches(remote *genieagents.GenieAgent, desired *resources.GenieAgentConfig) bool {
	actual := responseToGenieAgentConfig(remote)
	return actual.DisplayName == desired.DisplayName &&
		actual.Description == desired.Description &&
		actual.WarehouseId == desired.WarehouseId &&
		actual.ParentPath == desired.ParentPath &&
		structdiff.IsEqual(actual.Definition, desired.Definition)
}

// DoDelete sends no etag: using the last deployment's etag would prevent destroy
// after a remote definition edit.
func (resource *ResourceGenieAgent) DoDelete(ctx context.Context, id string, _ *resources.GenieAgentConfig) error {
	// Delete moves the agent to trash; NOT_FOUND afterwards means it is gone
	// (the trash is not readable through this API).
	return resource.client.GenieAgents.DeleteGenieAgent(ctx, genieagents.DeleteGenieAgentRequest{
		Name:            genieAgentNamePrefix + id,
		Etag:            "",
		ForceSendFields: nil,
	})
}
