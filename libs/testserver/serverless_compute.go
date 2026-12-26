package testserver

import (
	"encoding/json"
	"net/http"

	"github.com/databricks/databricks-sdk-go/service/compute"
)

func (s *FakeWorkspace) ComputePolicyCreate(req Request) Response {
	var policy compute.ComputePolicy
	if err := json.Unmarshal(req.Body, &policy); err != nil {
		return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", err.Error())
	}
	products := policy.AllowedComputeProducts
	if products == nil || (products.Automated == nil && products.Lakebase == nil) {
		return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE",
			"At least one compute product is required")
	}

	defer s.LockUnlock()()

	policy.ComputePolicyId = s.nextUUID()
	policy.CreateTime = nowTime(s)
	policy.CanManage = true
	policy.CanUse = true
	policy.IsDefault = false
	s.ComputePolicies[policy.ComputePolicyId] = policy
	return Response{Body: policy}
}

func (s *FakeWorkspace) ComputePolicy(req Request) Response {
	defer s.LockUnlock()()

	id := req.Vars["id"]
	policy, ok := s.ComputePolicies[id]
	if !ok {
		return apiError(http.StatusNotFound, "RESOURCE_DOES_NOT_EXIST",
			"Compute policy "+id+" does not exist")
	}
	if req.Method == http.MethodDelete {
		delete(s.ComputePolicies, id)
		return Response{}
	}
	return Response{Body: policy}
}

func (s *FakeWorkspace) ComputePoliciesList(req Request) Response {
	defer s.LockUnlock()()

	policies := listChildren(s.ComputePolicies, "")
	page, next, invalid := pageWithLimits(req, policies, 100, 150)
	if invalid != nil {
		return *invalid
	}
	return Response{Body: compute.ListComputePoliciesResponse{
		ComputePolicies: page,
		NextPageToken:   next,
	}}
}

func (s *FakeWorkspace) ServerlessComputesList(req Request) Response {
	defer s.LockUnlock()()

	page, next, invalid := pageWithLimits(req, s.ServerlessComputes, 100, 150)
	if invalid != nil {
		return *invalid
	}
	return Response{Body: compute.ListServerlessComputesResponse{
		ServerlessComputes: page,
		NextPageToken:      next,
	}}
}
