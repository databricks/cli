package testserver

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"

	"github.com/databricks/databricks-sdk-go/service/agentbricks"
)

// customLlmUpdatableFields are the JSON names of the custom LLM fields that update_mask can
// name; the server sets the others.
var customLlmUpdatableFields = []string{"agent_artifact_path", "datasets", "guidelines", "instructions", "name"}

func (s *FakeWorkspace) CustomLlmCreate(req Request) Response {
	var request agentbricks.CreateCustomLlmRequest
	if err := json.Unmarshal(req.Body, &request); err != nil {
		return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", "Invalid request body: "+err.Error())
	}
	if request.Name == "" || request.Instructions == "" {
		return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", "name and instructions are required")
	}

	defer s.LockUnlock()()

	llm := agentbricks.CustomLlm{
		Id:                s.nextUUID(),
		Name:              request.Name,
		Instructions:      request.Instructions,
		AgentArtifactPath: request.AgentArtifactPath,
		Datasets:          request.Datasets,
		Guidelines:        request.Guidelines,
		CreationTime:      s.nextTimestamp(),
		Creator:           s.CurrentUser().UserName,
		OptimizationState: agentbricks.StateCreated,
	}
	s.CustomLlms[llm.Id] = llm
	return Response{Body: llm}
}

func (s *FakeWorkspace) CustomLlmGet(id string) Response {
	defer s.LockUnlock()()

	llm, ok := s.CustomLlms[id]
	if !ok {
		return customLlmNotFound(id)
	}
	return Response{Body: llm}
}

// CustomLlmUpdate sets the fields that update_mask names, a comma-separated list of field
// names or "*" for all of them, to their values in custom_llm.
func (s *FakeWorkspace) CustomLlmUpdate(req Request, id string) Response {
	var request agentbricks.UpdateCustomLlmRequest
	if err := json.Unmarshal(req.Body, &request); err != nil {
		return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", "Invalid request body: "+err.Error())
	}
	if request.UpdateMask == "" {
		return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", "update_mask is required")
	}

	fields := map[string]json.RawMessage{}
	for name := range strings.SplitSeq(request.UpdateMask, ",") {
		name = strings.TrimSpace(name)
		switch {
		case name == "*":
			for _, field := range customLlmUpdatableFields {
				fields[field] = nil
			}
		case slices.Contains(customLlmUpdatableFields, name):
			fields[name] = nil
		default:
			return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", "update_mask names a field that can't be updated: "+name)
		}
	}

	defer s.LockUnlock()()

	llm, ok := s.CustomLlms[id]
	if !ok {
		return customLlmNotFound(id)
	}
	applyUpdatedFields(&llm, request.CustomLlm, fields)
	s.CustomLlms[id] = llm
	return Response{Body: llm}
}

func (s *FakeWorkspace) CustomLlmDelete(id string) Response {
	defer s.LockUnlock()()

	if _, ok := s.CustomLlms[id]; !ok {
		return customLlmNotFound(id)
	}
	delete(s.CustomLlms, id)
	return Response{}
}

// CustomLlmStartOptimize starts an optimization run. The fake runs none, so the run stays
// pending until it is canceled.
func (s *FakeWorkspace) CustomLlmStartOptimize(id string) Response {
	defer s.LockUnlock()()

	llm, ok := s.CustomLlms[id]
	if !ok {
		return customLlmNotFound(id)
	}
	llm.OptimizationState = agentbricks.StatePending
	s.CustomLlms[id] = llm
	return Response{Body: llm}
}

func (s *FakeWorkspace) CustomLlmCancelOptimize(id string) Response {
	defer s.LockUnlock()()

	llm, ok := s.CustomLlms[id]
	if !ok {
		return customLlmNotFound(id)
	}
	llm.OptimizationState = agentbricks.StateCancelled
	s.CustomLlms[id] = llm
	return Response{}
}

func customLlmNotFound(id string) Response {
	return apiError(http.StatusNotFound, "RESOURCE_DOES_NOT_EXIST", "Custom LLM "+id+" does not exist")
}
