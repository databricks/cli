package testserver

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"path"
	"strings"

	"github.com/databricks/databricks-sdk-go/service/environments"
)

const (
	environmentPrefix   = "workspace-base-environments/"
	environmentMetadata = "databricks.environments.v1." +
		"WorkspaceBaseEnvironmentOperationMetadata"
)

func saveBaseEnvironment(req Request) any {
	var input environments.WorkspaceBaseEnvironment
	if err := json.Unmarshal(req.Body, &input); err != nil {
		return apiError(400, "INVALID_PARAMETER_VALUE", err.Error())
	}
	ext := path.Ext(input.Filepath)
	if input.DisplayName == "" || (ext != ".yml" && ext != ".yaml") {
		return apiError(400, "INVALID_PARAMETER_VALUE",
			"A display name and a YAML filepath are required.")
	}

	s := req.Workspace
	defer s.LockUnlock()()

	if req.Method == http.MethodPatch {
		name := environmentPrefix + req.Vars["id"]
		env, ok := s.baseEnvironments[name]
		if !ok {
			return resourceNotFound[environments.WorkspaceBaseEnvironment](name)
		}
		// The environment type stays as it was on create.
		env.DisplayName = input.DisplayName
		env.Filepath = input.Filepath
		s.baseEnvironments[name] = env
		return startOperation(s.environmentOperations, "operations/"+req.Vars["id"],
			env, false, environmentMetadata)
	}

	query := req.URL.Query()
	requestID := query.Get("request_id")
	if operation, ok := s.environmentRequests[requestID]; ok {
		return longRunningOperation{Name: operation}
	}
	id := query.Get("workspace_base_environment_id")
	if id == "" {
		prefix := strings.Join(strings.Fields(strings.ToLower(input.DisplayName)), "-")
		id = fmt.Sprintf("%s-%s", prefix, req.Workspace.nextUUID())
	}
	name := environmentPrefix + id
	if _, exists := s.baseEnvironments[name]; exists {
		return apiError(409, "ALREADY_EXISTS", "Environment already exists: "+name)
	}
	if input.BaseEnvironmentType == "" {
		input.BaseEnvironmentType = environments.BaseEnvironmentTypeCpu
	}
	// The fake models a successful build without installing the YAML dependencies.
	env := environments.WorkspaceBaseEnvironment{
		Name:                name,
		DisplayName:         input.DisplayName,
		Filepath:            input.Filepath,
		BaseEnvironmentType: input.BaseEnvironmentType,
		Status:              environments.WorkspaceBaseEnvironmentCacheStatusCreated,
	}
	s.baseEnvironments[name] = env
	operation := "operations/" + id
	if requestID != "" {
		s.environmentRequests[requestID] = operation
	}
	return startOperation(s.environmentOperations, operation, env, true, "")
}

func refreshBaseEnvironment(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()

	name := environmentPrefix + req.Vars["id"]
	env, ok := s.baseEnvironments[name]
	if !ok {
		return resourceNotFound[environments.WorkspaceBaseEnvironment](name)
	}
	return startOperation(s.environmentOperations, "operations/"+req.Vars["id"],
		env, false, environmentMetadata)
}

func getEnvironmentOperation(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()
	return pollOperation(s.environmentOperations, "operations/"+req.Vars["id"])
}

func listBaseEnvironments(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()

	items := listChildren(s.baseEnvironments, "")
	page, next, err := pageByOffset(req, items, "page_size")
	if err != nil {
		return *err
	}
	return environments.ListWorkspaceBaseEnvironmentsResponse{
		WorkspaceBaseEnvironments: page,
		NextPageToken:             next,
	}
}

func deleteBaseEnvironment(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()

	name := environmentPrefix + req.Vars["id"]
	env, ok := s.baseEnvironments[name]
	if !ok {
		return resourceNotFound[environments.WorkspaceBaseEnvironment](name)
	}
	if env.IsDefault {
		return apiError(400, "INVALID_PARAMETER_VALUE",
			"Cannot delete a default workspace base environment.")
	}
	delete(s.baseEnvironments, name)
	operation := "operations/" + req.Vars["id"]
	delete(s.environmentOperations, operation)
	maps.DeleteFunc(s.environmentRequests, func(_, op string) bool {
		return op == operation
	})
	return Response{}
}

func defaultBaseEnvironment(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()

	if req.Method == http.MethodGet {
		return s.defaultEnvironment
	}
	var input environments.DefaultWorkspaceBaseEnvironment
	if err := json.Unmarshal(req.Body, &input); err != nil {
		return apiError(400, "INVALID_PARAMETER_VALUE", err.Error())
	}

	updated := s.defaultEnvironment
	for field := range strings.SplitSeq(req.URL.Query().Get("update_mask"), ",") {
		switch field {
		case "cpu_workspace_base_environment":
			updated.CpuWorkspaceBaseEnvironment = input.CpuWorkspaceBaseEnvironment
		case "gpu_workspace_base_environment":
			updated.GpuWorkspaceBaseEnvironment = input.GpuWorkspaceBaseEnvironment
		case "*":
			// Only explicit paths can unset a default.
			if input.CpuWorkspaceBaseEnvironment != "" {
				updated.CpuWorkspaceBaseEnvironment = input.CpuWorkspaceBaseEnvironment
			}
			if input.GpuWorkspaceBaseEnvironment != "" {
				updated.GpuWorkspaceBaseEnvironment = input.GpuWorkspaceBaseEnvironment
			}
		default:
			return apiError(400, "INVALID_PARAMETER_VALUE", "Invalid update mask: "+field)
		}
	}
	for _, target := range []struct {
		name string
		kind environments.BaseEnvironmentType
	}{
		{updated.CpuWorkspaceBaseEnvironment, environments.BaseEnvironmentTypeCpu},
		{updated.GpuWorkspaceBaseEnvironment, environments.BaseEnvironmentTypeGpu},
	} {
		if target.name == "" {
			continue
		}
		env, ok := s.baseEnvironments[target.name]
		if !ok {
			return resourceNotFound[environments.WorkspaceBaseEnvironment](target.name)
		}
		if env.BaseEnvironmentType != target.kind {
			return apiError(400, "INVALID_PARAMETER_VALUE",
				"Incorrect base environment type for "+target.name)
		}
	}
	s.defaultEnvironment = updated
	for name, env := range s.baseEnvironments {
		env.IsDefault = name == updated.CpuWorkspaceBaseEnvironment ||
			name == updated.GpuWorkspaceBaseEnvironment
		s.baseEnvironments[name] = env
	}
	return updated
}
