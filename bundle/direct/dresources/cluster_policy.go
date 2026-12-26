package dresources

import (
	"context"
	"fmt"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/utils"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/compute"
)

type ResourceClusterPolicy struct {
	client *databricks.WorkspaceClient
}

func (*ResourceClusterPolicy) New(client *databricks.WorkspaceClient) *ResourceClusterPolicy {
	return &ResourceClusterPolicy{client: client}
}

func (*ResourceClusterPolicy) PrepareState(input *resources.ClusterPolicy) *compute.CreatePolicy {
	cp := input.CreatePolicy
	// Copy the shadow fields, already normalized to JSON strings by ConfigureClusterPolicyDefinition.
	if s, ok := input.Definition.(string); ok {
		cp.Definition = s
	}
	if s, ok := input.PolicyFamilyDefinitionOverrides.(string); ok {
		cp.PolicyFamilyDefinitionOverrides = s
	}
	return &cp
}

// RemapState copies the config fields shared by Policy and CreatePolicy;
// output-only fields (policy_id, created_at_timestamp, creator_user_name, is_default) are not in the state.
func (*ResourceClusterPolicy) RemapState(remote *compute.Policy) *compute.CreatePolicy {
	return &compute.CreatePolicy{
		Definition:                      remote.Definition,
		Description:                     remote.Description,
		Libraries:                       remote.Libraries,
		MaxClustersPerUser:              remote.MaxClustersPerUser,
		Name:                            remote.Name,
		PolicyFamilyDefinitionOverrides: remote.PolicyFamilyDefinitionOverrides,
		PolicyFamilyId:                  remote.PolicyFamilyId,
		ForceSendFields:                 utils.FilterFields[compute.CreatePolicy](remote.ForceSendFields),
	}
}

func (r *ResourceClusterPolicy) DoRead(ctx context.Context, id string) (*compute.Policy, error) {
	return r.client.ClusterPolicies.GetByPolicyId(ctx, id)
}

func (r *ResourceClusterPolicy) DoCreate(ctx context.Context, config *compute.CreatePolicy) (string, *compute.Policy, error) {
	resp, err := r.client.ClusterPolicies.Create(ctx, *config)
	if err != nil {
		return "", nil, err
	}
	return resp.PolicyId, nil, nil
}

// FindCreated finds the policy a create of config makes. The backend assigns the id, but policy
// names are unique in the workspace, so the lookup goes by name; the read response names the
// creator. No remote state is returned: the framework reads the policy back, as after a create.
func (r *ResourceClusterPolicy) FindCreated(ctx context.Context, config *compute.CreatePolicy) (string, *compute.Policy, Creation, error) {
	found, err := r.findByName(ctx, config.Name)
	if err != nil {
		return "", nil, unknownCreation, err
	}
	return found.PolicyId, nil, Creation{Time: unixMilliTime(found.CreatedAtTimestamp), HasCreator: true, By: found.CreatorUserName, ThisDeploy: false}, nil
}

// RecoveryName names the policy by its name in recovery messages: its id is assigned by the backend.
func (*ResourceClusterPolicy) RecoveryName(config *compute.CreatePolicy) string {
	return "cluster policy " + config.Name
}

// findByName returns the policy named name, or an error apierr.IsMissing accepts if there is none.
// The SDK's ClusterPolicies.GetByName lists the policies too, but reports a missing one with a
// plain error that apierr.IsMissing rejects, so recovery could not tell it from a failed lookup.
func (r *ResourceClusterPolicy) findByName(ctx context.Context, name string) (*compute.Policy, error) {
	policies, err := r.client.ClusterPolicies.ListAll(ctx, compute.ListClusterPoliciesRequest{SortColumn: "", SortOrder: ""})
	if err != nil {
		return nil, err
	}
	for i := range policies {
		if policies[i].Name == name {
			return &policies[i], nil
		}
	}
	return nil, fmt.Errorf("no cluster policy named %q: %w", name, apierr.ErrNotFound)
}

func (r *ResourceClusterPolicy) DoUpdate(ctx context.Context, id string, config *compute.CreatePolicy, _ *PlanEntry) (*compute.Policy, error) {
	// The edit sends the whole policy, so repeating it leaves the same policy.
	return nil, retrySafe(r.client.ClusterPolicies.Edit(ctx, compute.EditPolicy{
		PolicyId:                        id,
		Name:                            config.Name,
		Definition:                      config.Definition,
		Description:                     config.Description,
		Libraries:                       config.Libraries,
		MaxClustersPerUser:              config.MaxClustersPerUser,
		PolicyFamilyDefinitionOverrides: config.PolicyFamilyDefinitionOverrides,
		PolicyFamilyId:                  config.PolicyFamilyId,
		ForceSendFields:                 utils.FilterFields[compute.EditPolicy](config.ForceSendFields),
	}))
}

func (r *ResourceClusterPolicy) DoDelete(ctx context.Context, id string, _ *compute.CreatePolicy) error {
	return r.client.ClusterPolicies.DeleteByPolicyId(ctx, id)
}
