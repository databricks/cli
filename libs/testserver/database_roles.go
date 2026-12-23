package testserver

import (
	"encoding/json"
	"net/http"

	"github.com/databricks/databricks-sdk-go/service/database"
)

func (s *FakeWorkspace) databaseRoleCreate(req Request) Response {
	defer s.LockUnlock()()

	instance := req.Vars["instance_name"]
	if _, ok := s.DatabaseInstances[instance]; !ok {
		return resourceNotFound[database.DatabaseInstance](instance)
	}
	var role database.DatabaseInstanceRole
	if err := json.Unmarshal(req.Body, &role); err != nil {
		return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", err.Error())
	}
	if role.Name == "" {
		return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE",
			"Role name is required.")
	}
	if _, ok := s.databaseRoles[instance][role.Name]; ok {
		return apiError(http.StatusConflict, "RESOURCE_ALREADY_EXISTS",
			"Role already exists in "+instance+": "+role.Name)
	}
	role.InstanceName = instance
	role.EffectiveAttributes = role.Attributes
	if s.databaseRoles[instance] == nil {
		s.databaseRoles[instance] = make(map[string]database.DatabaseInstanceRole)
	}
	s.databaseRoles[instance][role.Name] = role
	return Response{Body: role}
}

func (s *FakeWorkspace) databaseRoleGet(req Request) Response {
	defer s.LockUnlock()()

	role, ok := s.databaseRoles[req.Vars["instance_name"]][req.Vars["name"]]
	if !ok {
		return resourceNotFound[database.DatabaseInstanceRole](req.Vars["name"])
	}
	return Response{Body: role}
}

func (s *FakeWorkspace) databaseRoleList(req Request) Response {
	defer s.LockUnlock()()

	instance := req.Vars["instance_name"]
	if _, ok := s.DatabaseInstances[instance]; !ok {
		return resourceNotFound[database.DatabaseInstance](instance)
	}
	roles := listChildren(s.databaseRoles[instance], "")
	return pagedList(req, roles, "database_instance_roles")
}

func (s *FakeWorkspace) databaseRoleDelete(req Request) Response {
	defer s.LockUnlock()()

	instance, name := req.Vars["instance_name"], req.Vars["name"]
	if _, ok := s.DatabaseInstances[instance]; !ok {
		return resourceNotFound[database.DatabaseInstance](instance)
	}
	roles := s.databaseRoles[instance]
	if _, ok := roles[name]; !ok && req.URL.Query().Get("allow_missing") != "true" {
		return resourceNotFound[database.DatabaseInstanceRole](name)
	}
	delete(roles, name)
	return Response{}
}
