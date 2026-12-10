package dresources

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/dynvar"
	"github.com/databricks/cli/libs/iamutil"
	"github.com/databricks/cli/libs/structs/structvar"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/iam"
)

const (
	servicePrincipalUserRole    = "roles/servicePrincipal.user"
	servicePrincipalManagerRole = "roles/servicePrincipal.manager"
)

type ServicePrincipalGrant struct {
	Principal string `json:"principal"`
	CanUse    bool   `json:"can_use"`
	CanManage bool   `json:"can_manage"`
}

type ServicePrincipalPermissionsState struct {
	ApplicationID string                  `json:"application_id"`
	EmbeddedSlice []ServicePrincipalGrant `json:"__embed__,omitempty"`
}

type ResourceServicePrincipalPermissions struct {
	client *databricks.WorkspaceClient
}

func (*ResourceServicePrincipalPermissions) New(client *databricks.WorkspaceClient) *ResourceServicePrincipalPermissions {
	return &ResourceServicePrincipalPermissions{client: client}
}

func (*ResourceServicePrincipalPermissions) PrepareState(state *ServicePrincipalPermissionsState) *ServicePrincipalPermissionsState {
	return state
}

func (*ResourceServicePrincipalPermissions) PrepareInputConfig(input *[]resources.ServicePrincipalPermission, resourceKey string) (*structvar.StructVar, error) {
	parent, ok := strings.CutSuffix(resourceKey, ".permissions")
	if !ok {
		return nil, fmt.Errorf("invalid permissions resource key %q", resourceKey)
	}
	state := &ServicePrincipalPermissionsState{ApplicationID: "", EmbeddedSlice: make([]ServicePrincipalGrant, 0, len(*input))}
	refs := map[string]string{"application_id": "${" + parent + ".application_id}"}
	for i, permission := range *input {
		user, principal := iamutil.NormalizePrincipal(permission.UserName, permission.ServicePrincipalName)
		identity, count := "", 0
		for prefix, name := range map[string]string{"users/": user, "groups/": permission.GroupName, "servicePrincipals/": principal} {
			if name != "" {
				identity = prefix + name
				count++
			}
		}
		if count != 1 {
			return nil, errors.New("service principal permission must specify exactly one principal")
		}
		grant := ServicePrincipalGrant{Principal: identity, CanUse: true, CanManage: false}
		switch permission.Level {
		case resources.ServicePrincipalPermissionCanUse:
		case resources.ServicePrincipalPermissionCanManage:
			grant.CanManage = true
		default:
			return nil, fmt.Errorf("invalid service principal permission level %q", permission.Level)
		}
		state.EmbeddedSlice = append(state.EmbeddedSlice, grant)
		if _, ok := dynvar.NewRef(dyn.V(identity)); ok {
			refs[fmt.Sprintf("[%d].principal", i)] = identity
		}
	}
	return &structvar.StructVar{Value: state, Refs: refs}, nil
}

func servicePrincipalGrantKey(grant ServicePrincipalGrant) (string, string) {
	return "principal", grant.Principal
}

func (*ResourceServicePrincipalPermissions) KeyedSlices() map[string]any {
	return map[string]any{"": servicePrincipalGrantKey}
}

func parseServicePrincipalRuleSetName(name string) (string, error) {
	parts := strings.Split(name, "/")
	if len(parts) != 6 || parts[0] != "accounts" || parts[1] == "" || parts[2] != "servicePrincipals" || parts[3] == "" || parts[4] != "ruleSets" || parts[5] != "default" {
		return "", fmt.Errorf("invalid service principal rule-set name %q", name)
	}
	return parts[3], nil
}

func (r *ResourceServicePrincipalPermissions) ruleSetName(appID string) (string, error) {
	if r.client.Config.AccountID == "" {
		return "", errors.New("service principal permissions require workspace.account_id or DATABRICKS_ACCOUNT_ID")
	}
	return fmt.Sprintf("accounts/%s/servicePrincipals/%s/ruleSets/default", r.client.Config.AccountID, appID), nil
}

func servicePrincipalPermissionsFromRules(appID string, rules []iam.GrantRule) *ServicePrincipalPermissionsState {
	grants := map[string]ServicePrincipalGrant{}
	for _, rule := range rules {
		if rule.Role != servicePrincipalUserRole && rule.Role != servicePrincipalManagerRole {
			continue
		}
		for _, principal := range rule.Principals {
			grant := grants[principal]
			grant.Principal = principal
			if rule.Role == servicePrincipalUserRole {
				grant.CanUse = true
			} else {
				grant.CanManage = true
			}
			grants[principal] = grant
		}
	}
	state := &ServicePrincipalPermissionsState{ApplicationID: appID, EmbeddedSlice: nil}
	for _, principal := range slices.Sorted(maps.Keys(grants)) {
		state.EmbeddedSlice = append(state.EmbeddedSlice, grants[principal])
	}
	return state
}

func (r *ResourceServicePrincipalPermissions) DoRead(ctx context.Context, id string) (*ServicePrincipalPermissionsState, error) {
	appID, err := parseServicePrincipalRuleSetName(id)
	if err != nil {
		return nil, err
	}
	ruleSet, err := r.client.AccountAccessControlProxy.GetRuleSet(ctx, iam.GetRuleSetRequest{Name: id, Etag: ""})
	if err != nil {
		if apiErr, ok := errors.AsType[*apierr.APIError](err); ok && apiErr != nil {
			if apiErr.StatusCode == http.StatusNotFound {
				return nil, apierr.ErrNotFound
			}
			if apiErr.StatusCode == http.StatusBadRequest || apiErr.StatusCode == http.StatusForbidden {
				principals := r.client.ServicePrincipalsV2.List(ctx, iam.ListServicePrincipalsRequest{
					Attributes:         "",
					Count:              1,
					ExcludedAttributes: "",
					Filter:             fmt.Sprintf("applicationId eq %q", appID),
					SortBy:             "",
					SortOrder:          "",
					StartIndex:         0,
					ForceSendFields:    nil,
				})
				if !principals.HasNext(ctx) {
					return nil, apierr.ErrNotFound
				}
			}
		}
		return nil, err
	}
	return servicePrincipalPermissionsFromRules(appID, ruleSet.GrantRules), nil
}

func servicePrincipalRules(grants []ServicePrincipalGrant, current []iam.GrantRule) []iam.GrantRule {
	var managers, users []string
	for _, grant := range grants {
		if grant.CanManage {
			managers = append(managers, grant.Principal)
		}
		if grant.CanUse {
			users = append(users, grant.Principal)
		}
	}
	slices.Sort(managers)
	slices.Sort(users)
	var rules []iam.GrantRule
	if len(managers) > 0 {
		rules = append(rules, iam.GrantRule{Role: servicePrincipalManagerRole, Principals: managers})
	}
	if len(users) > 0 {
		rules = append(rules, iam.GrantRule{Role: servicePrincipalUserRole, Principals: users})
	}
	for _, rule := range current {
		if rule.Role != servicePrincipalManagerRole && rule.Role != servicePrincipalUserRole {
			rules = append(rules, rule)
		}
	}
	return rules
}

func equivalentRuleSets(a, b []iam.GrantRule) bool {
	normalize := func(rules []iam.GrantRule) map[string][]string {
		roles := make(map[string][]string)
		for _, rule := range rules {
			roles[rule.Role] = append(roles[rule.Role], rule.Principals...)
		}
		for role := range roles {
			slices.Sort(roles[role])
			roles[role] = slices.Compact(roles[role])
		}
		return roles
	}
	return reflect.DeepEqual(normalize(a), normalize(b))
}

func (r *ResourceServicePrincipalPermissions) setRules(ctx context.Context, id string, state *ServicePrincipalPermissionsState) error {
	current, err := r.client.AccountAccessControlProxy.GetRuleSet(ctx, iam.GetRuleSetRequest{Name: id, Etag: ""})
	if err != nil {
		return err
	}
	rules := servicePrincipalRules(state.EmbeddedSlice, current.GrantRules)
	_, err = r.client.AccountAccessControlProxy.UpdateRuleSet(ctx, iam.UpdateRuleSetRequest{
		Name: id,
		RuleSet: iam.RuleSetUpdateRequest{
			Name:       id,
			Etag:       current.Etag,
			GrantRules: rules,
		},
	})
	if err != nil {
		if apiErr, ok := errors.AsType[*apierr.APIError](err); ok && apiErr != nil && apiErr.StatusCode == http.StatusConflict {
			latest, readErr := r.client.AccountAccessControlProxy.GetRuleSet(ctx, iam.GetRuleSetRequest{Name: id, Etag: ""})
			if readErr == nil && equivalentRuleSets(latest.GrantRules, servicePrincipalRules(state.EmbeddedSlice, latest.GrantRules)) {
				return nil
			}
		}
		return err
	}
	return nil
}

func (r *ResourceServicePrincipalPermissions) DoCreate(ctx context.Context, state *ServicePrincipalPermissionsState) (string, *ServicePrincipalPermissionsState, error) {
	id, err := r.ruleSetName(state.ApplicationID)
	if err != nil {
		return "", nil, err
	}
	if err := r.setRules(ctx, id, state); err != nil {
		return "", nil, retrySafe(err)
	}
	return id, state, nil
}

func (r *ResourceServicePrincipalPermissions) DoUpdate(ctx context.Context, id string, state *ServicePrincipalPermissionsState, _ *PlanEntry) (*ServicePrincipalPermissionsState, error) {
	if err := r.setRules(ctx, id, state); err != nil {
		return nil, err
	}
	return state, nil
}

func (r *ResourceServicePrincipalPermissions) DoUpdateWithID(ctx context.Context, _ string, state *ServicePrincipalPermissionsState, _ *PlanEntry) (string, *ServicePrincipalPermissionsState, error) {
	id, err := r.ruleSetName(state.ApplicationID)
	if err != nil {
		return "", nil, err
	}
	if err := r.setRules(ctx, id, state); err != nil {
		return "", nil, err
	}
	return id, state, nil
}
