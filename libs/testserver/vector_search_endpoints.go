package testserver

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/databricks/databricks-sdk-go/service/vectorsearch"
)

func (s *FakeWorkspace) VectorSearchEndpointCreate(req Request) Response {
	defer s.LockUnlock()()

	var createReq vectorsearch.CreateEndpoint
	if err := json.Unmarshal(req.Body, &createReq); err != nil {
		return Response{
			Body:       fmt.Sprintf("cannot unmarshal request body: %s", err),
			StatusCode: http.StatusBadRequest,
		}
	}

	if _, exists := s.VectorSearchEndpoints[createReq.Name]; exists {
		return apiError(http.StatusConflict, "ALREADY_EXISTS",
			fmt.Sprintf("AI Search endpoint %s already exists. Please try again with a different endpoint name.", createReq.Name))
	}

	endpoint := vectorsearch.EndpointInfo{
		BudgetPolicyId:          createReq.BudgetPolicyId,
		EffectiveBudgetPolicyId: createReq.BudgetPolicyId,
		Creator:                 s.MeUser(req.Token).UserName,
		CreationTimestamp:       req.nowMilli(),
		EndpointType:            createReq.EndpointType,
		Id:                      s.nextUUID(),
		LastUpdatedUser:         s.MeUser(req.Token).UserName,
		Name:                    createReq.Name,
		EndpointStatus: &vectorsearch.EndpointStatus{
			// Online from the first read after the create (see MapGetSettled).
			State: vectorsearch.EndpointStatusStateProvisioning,
		},
		ScalingInfo: &vectorsearch.EndpointScalingInfo{
			RequestedTargetQps: createReq.TargetQps,
		},
	}
	endpoint.LastUpdatedTimestamp = endpoint.CreationTimestamp

	s.VectorSearchEndpoints[createReq.Name] = endpoint

	return Response{
		Body: endpoint,
	}
}

func (s *FakeWorkspace) VectorSearchEndpointUpdateBudgetPolicy(req Request, endpointName string) Response {
	defer s.LockUnlock()()

	var patchReq vectorsearch.PatchEndpointBudgetPolicyRequest
	if err := json.Unmarshal(req.Body, &patchReq); err != nil {
		return Response{
			Body:       fmt.Sprintf("cannot unmarshal request body: %s", err),
			StatusCode: http.StatusBadRequest,
		}
	}

	endpoint, exists := s.VectorSearchEndpoints[endpointName]
	if !exists {
		return apiError(http.StatusNotFound, "RESOURCE_DOES_NOT_EXIST",
			fmt.Sprintf("Vector search endpoint %s not found", endpointName))
	}

	endpoint.BudgetPolicyId = patchReq.BudgetPolicyId
	endpoint.EffectiveBudgetPolicyId = patchReq.BudgetPolicyId // assume it always becomes the effective policy
	endpoint.LastUpdatedTimestamp = s.nowMilli()
	endpoint.LastUpdatedUser = s.CurrentUser().UserName

	s.VectorSearchEndpoints[endpointName] = endpoint

	return Response{
		Body: vectorsearch.PatchEndpointBudgetPolicyResponse{
			EffectiveBudgetPolicyId: endpoint.EffectiveBudgetPolicyId,
		},
	}
}

func (s *FakeWorkspace) VectorSearchEndpointUpdate(req Request, endpointName string) Response {
	defer s.LockUnlock()()

	var patchReq vectorsearch.PatchEndpointRequest
	if err := json.Unmarshal(req.Body, &patchReq); err != nil {
		return Response{
			Body:       fmt.Sprintf("cannot unmarshal request body: %s", err),
			StatusCode: http.StatusBadRequest,
		}
	}

	endpoint, exists := s.VectorSearchEndpoints[endpointName]
	if !exists {
		return apiError(http.StatusNotFound, "RESOURCE_DOES_NOT_EXIST",
			fmt.Sprintf("Vector search endpoint %s not found", endpointName))
	}

	if endpoint.ScalingInfo == nil {
		endpoint.ScalingInfo = &vectorsearch.EndpointScalingInfo{}
	}
	// Only apply target_qps when the caller actually sent it: like the real backend, an absent
	// field (a zero value dropped by omitempty) leaves the old value in place.
	fields, _ := parseUpdateFields(req.Body)
	if _, ok := fields["target_qps"]; ok {
		endpoint.ScalingInfo.RequestedTargetQps = patchReq.TargetQps
		// -1 clears target_qps, as if it had never been set.
		if patchReq.TargetQps == -1 {
			endpoint.ScalingInfo.RequestedTargetQps = 0
		}
	}
	endpoint.LastUpdatedTimestamp = s.nowMilli()
	endpoint.LastUpdatedUser = s.CurrentUser().UserName

	s.VectorSearchEndpoints[endpointName] = endpoint

	return Response{
		Body: endpoint,
	}
}

func (s *FakeWorkspace) setEndpointState(
	name string, state vectorsearch.EndpointStatusState,
) Response {
	defer s.LockUnlock()()

	endpoint, ok := s.VectorSearchEndpoints[name]
	if !ok {
		return apiError(http.StatusNotFound, "RESOURCE_DOES_NOT_EXIST",
			"Vector search endpoint "+name+" not found")
	}
	endpoint.EndpointStatus = &vectorsearch.EndpointStatus{State: state}
	endpoint.LastUpdatedTimestamp = s.nowMilli()
	endpoint.LastUpdatedUser = s.CurrentUser().UserName
	s.VectorSearchEndpoints[name] = endpoint
	return Response{Body: endpoint}
}

func (s *FakeWorkspace) updateEndpointTags(req Request, name string) Response {
	defer s.LockUnlock()()

	var update vectorsearch.UpdateEndpointCustomTagsRequest
	if err := json.Unmarshal(req.Body, &update); err != nil {
		return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", err.Error())
	}
	endpoint, ok := s.VectorSearchEndpoints[name]
	if !ok {
		return apiError(http.StatusNotFound, "RESOURCE_DOES_NOT_EXIST",
			"Vector search endpoint "+name+" not found")
	}
	endpoint.CustomTags = update.CustomTags
	endpoint.LastUpdatedTimestamp = req.nowMilli()
	endpoint.LastUpdatedUser = s.CurrentUser().UserName
	s.VectorSearchEndpoints[name] = endpoint
	return Response{Body: vectorsearch.UpdateEndpointCustomTagsResponse{
		Name:       name,
		CustomTags: endpoint.CustomTags,
	}}
}
