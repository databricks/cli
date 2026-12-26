package testserver

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/databricks/databricks-sdk-go/service/oauth2"
)

func (s *FakeWorkspace) AccountFederationPoliciesCreate(req Request, accountID string) Response {
	var policy oauth2.FederationPolicy
	if err := json.Unmarshal(req.Body, &policy); err != nil {
		return Response{StatusCode: http.StatusBadRequest, Body: fmt.Sprintf("request parsing error: %s", err)}
	}

	// Databricks assigns the ID when the request has no policy_id.
	policyID := req.URL.Query().Get("policy_id")
	if policyID == "" {
		policyID = s.nextUUID()
	}
	name := "accounts/" + accountID + "/federationPolicies/" + policyID

	defer s.LockUnlock()()

	if _, exists := s.AccountFederationPolicies[name]; exists {
		return apiError(http.StatusConflict, "RESOURCE_ALREADY_EXISTS", "Federation policy "+name+" already exists")
	}
	policy.Name = name
	policy.PolicyId = policyID
	policy.Uid = s.nextUUID()
	policy.CreateTime = s.now().UTC().Format(time.RFC3339)
	s.AccountFederationPolicies[name] = policy
	return Response{Body: policy}
}

func (s *FakeWorkspace) AccountFederationPoliciesList(req Request, accountID string) Response {
	defer s.LockUnlock()()

	policies := listChildren(s.AccountFederationPolicies, "accounts/"+accountID+"/federationPolicies/")
	page, nextPageToken, invalid := pageByOffset(req, policies, "page_size")
	if invalid != nil {
		return *invalid
	}
	return Response{Body: oauth2.ListFederationPoliciesResponse{Policies: page, NextPageToken: nextPageToken}}
}
