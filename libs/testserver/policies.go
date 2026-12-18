package testserver

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/databricks/databricks-sdk-go/service/catalog"
)

// policyKey is the key of a policy in FakeWorkspace.Policies. A policy name is unique per
// securable, and the API addresses a policy by all three.
func policyKey(onSecurableType, onSecurableFullname, name string) string {
	return onSecurableType + "/" + onSecurableFullname + "/" + name
}

func policyNotFound(key string) Response {
	return Response{
		StatusCode: http.StatusNotFound,
		Body: map[string]string{
			"error_code": "RESOURCE_DOES_NOT_EXIST",
			"message":    fmt.Sprintf("Policy '%s' does not exist.", key),
		},
	}
}

func policyBadRequest(message string) Response {
	return Response{
		StatusCode: http.StatusBadRequest,
		Body: map[string]string{
			"error_code": "INVALID_PARAMETER_VALUE",
			"message":    message,
		},
	}
}

// validatePolicy checks the constraints the API enforces on a service policy.
func validatePolicy(p catalog.PolicyInfo) *Response {
	if p.PolicyType != catalog.PolicyTypePolicyTypeService {
		return nil
	}
	if p.Service == nil {
		resp := policyBadRequest("service is required for policy type POLICY_TYPE_SERVICE")
		return &resp
	}
	if p.WhenCondition != "" || len(p.MatchColumns) > 0 {
		resp := policyBadRequest("when_condition and match_columns are not supported for service policies")
		return &resp
	}
	return nil
}

// PoliciesCreate fakes POST /api/2.1/unity-catalog/policies.
func (s *FakeWorkspace) PoliciesCreate(req Request) Response {
	defer s.LockUnlock()()

	var policy catalog.PolicyInfo
	if err := json.Unmarshal(req.Body, &policy); err != nil {
		return Response{
			Body:       fmt.Sprintf("internal error: %s", err),
			StatusCode: http.StatusInternalServerError,
		}
	}

	if policy.Name == "" || policy.OnSecurableType == "" || policy.OnSecurableFullname == "" {
		return policyBadRequest("name, on_securable_type and on_securable_fullname are required")
	}
	if resp := validatePolicy(policy); resp != nil {
		return *resp
	}

	key := policyKey(string(policy.OnSecurableType), policy.OnSecurableFullname, policy.Name)
	if _, exists := s.Policies[key]; exists {
		return Response{
			StatusCode: http.StatusConflict,
			Body: map[string]string{
				"error_code": "ALREADY_EXISTS",
				"message":    fmt.Sprintf("Policy '%s' already exists", key),
			},
		}
	}

	now := req.nowMilli()
	policy.Id = nextUUID()
	policy.CreatedAt = now
	policy.CreatedBy = s.CurrentUser().UserName
	policy.UpdatedAt = now
	policy.UpdatedBy = s.CurrentUser().UserName

	s.Policies[key] = policy
	return Response{Body: policy}
}

func (s *FakeWorkspace) PoliciesGet(onSecurableType, onSecurableFullname, name string) Response {
	defer s.LockUnlock()()

	key := policyKey(onSecurableType, onSecurableFullname, name)
	policy, ok := s.Policies[key]
	if !ok {
		return policyNotFound(key)
	}
	return Response{Body: policy}
}

// PoliciesUpdate fakes PATCH /api/2.1/unity-catalog/policies/{type}/{fullname}/{name}.
//   - A mask that lists fields applies only those fields; a listed field missing from the body is
//     cleared.
//   - "*" is a full replacement: every field the body sets is applied, and comment,
//     except_principals and when_condition are cleared when the body leaves them out.
//     match_columns is cleared too, but only when the body also sets the policy options.
//   - No mask applies every field the body sets and keeps the rest.
func (s *FakeWorkspace) PoliciesUpdate(req Request, onSecurableType, onSecurableFullname, name string) Response {
	defer s.LockUnlock()()

	key := policyKey(onSecurableType, onSecurableFullname, name)
	existing, ok := s.Policies[key]
	if !ok {
		return policyNotFound(key)
	}

	var incoming catalog.PolicyInfo
	if err := json.Unmarshal(req.Body, &incoming); err != nil {
		return Response{
			Body:       fmt.Sprintf("internal error: %s", err),
			StatusCode: http.StatusInternalServerError,
		}
	}

	mask := req.URL.Query().Get("update_mask")
	var fields []string
	if mask != "" && mask != "*" {
		fields = strings.Split(mask, ",")
	}
	optionsSet := incoming.ColumnMask != nil || incoming.Deny != nil || incoming.Grant != nil ||
		incoming.RowFilter != nil || incoming.Service != nil
	fullReplacement := map[string]bool{
		"comment":           true,
		"except_principals": true,
		"when_condition":    true,
		"match_columns":     optionsSet,
	}
	apply := func(field string, set bool) bool {
		if mask == "*" {
			return set || fullReplacement[field]
		}
		if fields == nil {
			return set
		}
		return slices.Contains(fields, field)
	}

	if apply("column_mask", incoming.ColumnMask != nil) {
		existing.ColumnMask = incoming.ColumnMask
	}
	if apply("comment", incoming.Comment != "") {
		existing.Comment = incoming.Comment
	}
	if apply("deny", incoming.Deny != nil) {
		existing.Deny = incoming.Deny
	}
	if apply("except_principals", incoming.ExceptPrincipals != nil) {
		existing.ExceptPrincipals = incoming.ExceptPrincipals
	}
	if apply("for_securable_type", incoming.ForSecurableType != "") {
		existing.ForSecurableType = incoming.ForSecurableType
	}
	if apply("grant", incoming.Grant != nil) {
		existing.Grant = incoming.Grant
	}
	if apply("match_columns", incoming.MatchColumns != nil) {
		existing.MatchColumns = incoming.MatchColumns
	}
	if apply("policy_type", incoming.PolicyType != "") && incoming.PolicyType != existing.PolicyType {
		return policyBadRequest("policy_type cannot be changed")
	}
	if apply("row_filter", incoming.RowFilter != nil) {
		existing.RowFilter = incoming.RowFilter
	}
	if apply("service", incoming.Service != nil) {
		existing.Service = incoming.Service
	}
	if apply("to_principals", incoming.ToPrincipals != nil) {
		existing.ToPrincipals = incoming.ToPrincipals
	}
	if apply("when_condition", incoming.WhenCondition != "") {
		existing.WhenCondition = incoming.WhenCondition
	}

	newKey := key
	if apply("name", incoming.Name != "") && incoming.Name != existing.Name {
		if incoming.Name == "" {
			return policyBadRequest("name cannot be empty")
		}
		newKey = policyKey(onSecurableType, onSecurableFullname, incoming.Name)
		if _, exists := s.Policies[newKey]; exists {
			return Response{
				StatusCode: http.StatusConflict,
				Body: map[string]string{
					"error_code": "ALREADY_EXISTS",
					"message":    fmt.Sprintf("Policy '%s' already exists", newKey),
				},
			}
		}
		existing.Name = incoming.Name
	}

	if resp := validatePolicy(existing); resp != nil {
		return *resp
	}

	existing.UpdatedAt = req.nowMilli()
	existing.UpdatedBy = s.CurrentUser().UserName

	delete(s.Policies, key)
	s.Policies[newKey] = existing
	return Response{Body: existing}
}

func (s *FakeWorkspace) PoliciesDelete(onSecurableType, onSecurableFullname, name string) Response {
	defer s.LockUnlock()()

	key := policyKey(onSecurableType, onSecurableFullname, name)
	if _, ok := s.Policies[key]; !ok {
		return policyNotFound(key)
	}
	delete(s.Policies, key)
	return Response{Body: map[string]string{}}
}
