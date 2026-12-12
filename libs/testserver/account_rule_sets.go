package testserver

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/databricks/databricks-sdk-go/service/iam"
)

func ruleSetPrincipalID(name string) string {
	parts := strings.Split(name, "/")
	if len(parts) != 6 || parts[0] != "accounts" || parts[2] != "servicePrincipals" || parts[4] != "ruleSets" || parts[5] != "default" {
		return ""
	}
	return parts[3]
}

// getAccountRuleSet requires the workspace lock.
func (s *FakeWorkspace) getAccountRuleSet(name string) (iam.RuleSetResponse, bool) {
	appID := ruleSetPrincipalID(name)
	creator, exists := s.spCreators[appID]
	if !exists || s.deletedPrincipalApps[appID] {
		return iam.RuleSetResponse{}, false
	}
	if state, ok := s.ruleSets[appID]; ok {
		return state, true
	}
	state := iam.RuleSetResponse{
		Name: name,
		Etag: "1",
		GrantRules: []iam.GrantRule{{
			Role:       "roles/servicePrincipal.manager",
			Principals: []string{creator},
		}},
	}
	s.ruleSets[appID] = state
	return state, true
}

func (s *FakeWorkspace) GetAccountRuleSet(req Request) any {
	defer s.LockUnlock()()
	state, ok := s.getAccountRuleSet(req.URL.Query().Get("name"))
	if !ok {
		return Response{StatusCode: 404}
	}
	return Response{Body: state}
}

func (s *FakeWorkspace) UpdateAccountRuleSet(req Request) any {
	var request iam.UpdateRuleSetRequest
	if err := json.Unmarshal(req.Body, &request); err != nil {
		return Response{StatusCode: 400, Body: fmt.Sprintf("request parsing error: %s", err)}
	}
	defer s.LockUnlock()()
	old, ok := s.getAccountRuleSet(request.Name)
	if !ok {
		return Response{StatusCode: 404}
	}
	version, _ := strconv.Atoi(old.Etag)
	state := iam.RuleSetResponse{
		Name:       request.Name,
		Etag:       strconv.Itoa(version + 1),
		GrantRules: request.RuleSet.GrantRules,
	}
	s.ruleSets[ruleSetPrincipalID(request.Name)] = state
	return Response{Body: state}
}
