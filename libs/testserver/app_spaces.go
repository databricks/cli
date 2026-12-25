package testserver

import (
	"encoding/json"
	"regexp"
	"sync"

	"github.com/databricks/databricks-sdk-go/service/apps"
)

var appSpaceName = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)
})

func createAppSpace(req Request) any {
	var input apps.Space
	if err := json.Unmarshal(req.Body, &input); err != nil {
		return apiError(400, "INVALID_PARAMETER_VALUE", err.Error())
	}
	if !appSpaceName().MatchString(input.Name) {
		return apiError(400, "INVALID_PARAMETER_VALUE", "Invalid app space name.")
	}

	s := req.Workspace
	defer s.LockUnlock()()

	if _, exists := s.appSpaces[input.Name]; exists {
		return apiError(409, "ALREADY_EXISTS", "App space already exists: "+input.Name)
	}
	space := apps.Space{
		Name:          input.Name,
		Description:   input.Description,
		AssumeGroupId: input.AssumeGroupId,
		Resources:     input.Resources,
		UserApiScopes: input.UserApiScopes,
		UsagePolicyId: input.UsagePolicyId,
		Creator:       s.CurrentUser().UserName,
		Id:            req.Workspace.nextUUID(),
		SpaceType:     apps.SpaceTypeSpaceTypeStandard,
		Status:        &apps.SpaceStatus{State: apps.SpaceStatusSpaceStateSpaceActive},
	}
	s.appSpaces[space.Name] = space
	return startOperation(s.spaceOperations, space.Name, space, true, "")
}

func deleteAppSpace(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()

	name := req.Vars["name"]
	if _, exists := s.appSpaces[name]; !exists {
		return resourceNotFound[apps.Space](name)
	}
	delete(s.appSpaces, name)
	return startOperation(s.spaceOperations, name, struct{}{}, false,
		"databricks.apps.SpaceOperationMetadata")
}

func getSpaceOperation(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()
	return pollOperation(s.spaceOperations, req.Vars["name"])
}

func listAppSpaces(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()

	spaces, next, err := pageByOffset(req, listChildren(s.appSpaces, ""), "page_size")
	if err != nil {
		return *err
	}
	return apps.ListSpacesResponse{Spaces: spaces, NextPageToken: next}
}
