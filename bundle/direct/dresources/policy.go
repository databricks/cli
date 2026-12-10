package dresources

import (
	"context"
	"time"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/catalog"
)

// Unity Catalog ABAC policy.
// API: https://docs.databricks.com/api/workspace/policies
// Terraform: databricks_policy_info
//
// The state and remote types are both catalog.PolicyInfo, so RemapState is not needed. The ID is
// "<on_securable_type>,<on_securable_fullname>,<name>" (see resources.PolicyID), built from the
// API response so that it carries the names as the backend stores them.
type ResourcePolicy struct {
	client *databricks.WorkspaceClient
}

func (*ResourcePolicy) New(client *databricks.WorkspaceClient) *ResourcePolicy {
	return &ResourcePolicy{client: client}
}

func (*ResourcePolicy) PrepareState(input *resources.Policy) *catalog.PolicyInfo {
	state := input.PolicyInfo
	// Output-only fields are not in the bundle schema. Zeroing them keeps them out of the local
	// diff even if a config sets them anyway.
	state.Id = ""
	state.CreatedAt = 0
	state.CreatedBy = ""
	state.UpdatedAt = 0
	state.UpdatedBy = ""
	state.GovernedTags = nil
	return &state
}

func policyIDFromInfo(info *catalog.PolicyInfo) string {
	return resources.PolicyID(string(info.OnSecurableType), info.OnSecurableFullname, info.Name)
}

func (r *ResourcePolicy) DoRead(ctx context.Context, id string) (*catalog.PolicyInfo, error) {
	req, err := resources.GetPolicyRequestFromID(id)
	if err != nil {
		return nil, err
	}
	return r.client.Policies.GetPolicy(ctx, req)
}

func (r *ResourcePolicy) DoCreate(ctx context.Context, config *catalog.PolicyInfo) (string, *catalog.PolicyInfo, error) {
	create := func(ctx context.Context) (*catalog.PolicyInfo, error) {
		return r.client.Policies.CreatePolicy(ctx, catalog.CreatePolicyRequest{PolicyInfo: *config})
	}
	start := time.Now()
	resp, err := create(ctx)
	if err != nil {
		// The bundle chooses the name, and it is unique per securable.
		id := policyIDFromInfo(config)
		resp, err = recoverCreate(ctx, createRecovery[catalog.PolicyInfo, *catalog.PolicyInfo]{
			name:  "policy " + id,
			start: start,
			get: func(ctx context.Context) (*catalog.PolicyInfo, error) {
				return r.DoRead(ctx, id)
			},
			createTime:    func(found *catalog.PolicyInfo) (time.Time, bool) { return unixMilliTime(found.CreatedAt) },
			alreadyExists: isAlreadyExists,
			createdByCaller: func(ctx context.Context, found *catalog.PolicyInfo) (bool, error) {
				return createdByCurrentUser(ctx, found.CreatedBy)
			},
			use:    useFound[catalog.PolicyInfo],
			create: repeatCreate(create),
		}, err)
		if err != nil {
			return "", nil, err
		}
	}
	return policyIDFromInfo(resp), resp, nil
}

// policyUpdateMask lists every field the bundle may change in place, the same list the Terraform
// provider sends. A static list rather than "*": the API applies "*" only to the fields present in
// the request, so removing comment or except_principals from the config would not clear them,
// while a field named in the mask and absent from the request is cleared. The options of the other
// policy types (row_filter, column_mask, grant, deny) are named too; they are unset on a policy of
// another type, so naming them clears nothing.
//
// Not in the mask: on_securable_type, on_securable_fullname (recreate_on_changes, and they address
// the policy in the URL) and the output-only fields. name is added only by DoUpdateWithID.
const policyUpdateMask = "column_mask,comment,deny,except_principals,for_securable_type,grant,match_columns,policy_type,row_filter,service,to_principals,when_condition"

func (r *ResourcePolicy) update(ctx context.Context, id string, config *catalog.PolicyInfo, updateMask string) (*catalog.PolicyInfo, error) {
	req, err := resources.GetPolicyRequestFromID(id)
	if err != nil {
		return nil, err
	}
	return r.client.Policies.UpdatePolicy(ctx, catalog.UpdatePolicyRequest{
		OnSecurableType:     req.OnSecurableType,
		OnSecurableFullname: req.OnSecurableFullname,
		Name:                req.Name,
		PolicyInfo:          *config,
		UpdateMask:          updateMask,
		ForceSendFields:     nil,
	})
}

func (r *ResourcePolicy) DoUpdate(ctx context.Context, id string, config *catalog.PolicyInfo, _ *PlanEntry) (*catalog.PolicyInfo, error) {
	return r.update(ctx, id, config, policyUpdateMask)
}

// DoUpdateWithID renames the policy: the API renames it when the request body carries a new name
// and the mask names it. The ID ends with the name, so it changes too.
func (r *ResourcePolicy) DoUpdateWithID(ctx context.Context, id string, config *catalog.PolicyInfo, _ *PlanEntry) (string, *catalog.PolicyInfo, error) {
	resp, err := r.update(ctx, id, config, policyUpdateMask+",name")
	if err != nil {
		return "", nil, err
	}
	return policyIDFromInfo(resp), resp, nil
}

func (r *ResourcePolicy) DoDelete(ctx context.Context, id string, _ *catalog.PolicyInfo) error {
	req, err := resources.GetPolicyRequestFromID(id)
	if err != nil {
		return err
	}
	_, err = r.client.Policies.DeletePolicy(ctx, catalog.DeletePolicyRequest(req))
	return err
}
