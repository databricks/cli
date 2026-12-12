package dresources

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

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
	create := func(ctx context.Context) (*compute.Policy, error) {
		resp, err := r.client.ClusterPolicies.Create(ctx, *config)
		if err != nil {
			return nil, err
		}
		// Only the id is used: the framework reads the policy back.
		return &compute.Policy{
			PolicyId:                        resp.PolicyId,
			CreatedAtTimestamp:              0,
			CreatorUserName:                 "",
			Definition:                      "",
			Description:                     "",
			IsDefault:                       false,
			Libraries:                       nil,
			MaxClustersPerUser:              0,
			Name:                            "",
			PolicyFamilyDefinitionOverrides: "",
			PolicyFamilyId:                  "",
			ForceSendFields:                 nil,
		}, nil
	}
	start := time.Now()
	policy, err := create(ctx)
	if err != nil {
		// The backend assigns the id, but policy names are unique in the workspace, so the lookup
		// goes by name.
		policy, err = recoverCreate(ctx, createRecovery[compute.Policy, *compute.Policy]{
			name:  "cluster policy " + config.Name,
			start: start,
			get: func(ctx context.Context) (*compute.Policy, error) {
				return r.findByName(ctx, config.Name)
			},
			createTime:    func(found *compute.Policy) (time.Time, bool) { return unixMilliTime(found.CreatedAtTimestamp) },
			alreadyExists: isClusterPolicyNameTaken,
			createdByCaller: func(ctx context.Context, found *compute.Policy) (bool, error) {
				return createdByCurrentUser(ctx, found.CreatorUserName)
			},
			use:    useFound[compute.Policy],
			create: repeatCreate(create),
		}, err)
	}
	if err != nil {
		return "", nil, err
	}
	// The remote state is read back by the framework, as after a create that did not fail.
	return policy.PolicyId, nil, nil
}

// findByName returns the policy named name, or an error apierr.IsMissing accepts if there is none.
// The API has no lookup by name, so it lists the policies.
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

// isClusterPolicyNameTaken reports whether a policy create failed because the name is taken. The
// backend answers with 400 INVALID_PARAMETER_VALUE, "Cluster Policy with name `NAME` already
// exists", which it also uses for other invalid requests, so match the message.
func isClusterPolicyNameTaken(err error) bool {
	apiErr, ok := errors.AsType[*apierr.APIError](err)
	return ok && apiErr.StatusCode == http.StatusBadRequest && strings.Contains(apiErr.Message, "already exists")
}

func (r *ResourceClusterPolicy) DoUpdate(ctx context.Context, id string, config *compute.CreatePolicy, _ *PlanEntry) (*compute.Policy, error) {
	return nil, r.client.ClusterPolicies.Edit(ctx, compute.EditPolicy{
		PolicyId:                        id,
		Name:                            config.Name,
		Definition:                      config.Definition,
		Description:                     config.Description,
		Libraries:                       config.Libraries,
		MaxClustersPerUser:              config.MaxClustersPerUser,
		PolicyFamilyDefinitionOverrides: config.PolicyFamilyDefinitionOverrides,
		PolicyFamilyId:                  config.PolicyFamilyId,
		ForceSendFields:                 utils.FilterFields[compute.EditPolicy](config.ForceSendFields),
	})
}

func (r *ResourceClusterPolicy) DoDelete(ctx context.Context, id string, _ *compute.CreatePolicy) error {
	return r.client.ClusterPolicies.DeleteByPolicyId(ctx, id)
}
