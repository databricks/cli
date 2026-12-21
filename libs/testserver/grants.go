package testserver

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/databricks/databricks-sdk-go/service/catalog"
)

// notImpliedByAllPrivileges are the privileges UC does not include in
// ALL_PRIVILEGES, so granting or revoking ALL_PRIVILEGES never affects them.
var notImpliedByAllPrivileges = map[catalog.Privilege]bool{
	catalog.PrivilegeManage:              true,
	catalog.PrivilegeReadMetadata:        true,
	catalog.PrivilegeExternalUseSchema:   true,
	catalog.PrivilegeExternalUseLocation: true,
}

func grantsKey(securableType, fullName string) string {
	return strings.ToUpper(securableType) + ":" + fullName
}

func (s *FakeWorkspace) GrantsUpdate(req Request, securableType, fullName string) Response {
	var request catalog.UpdatePermissions
	if err := json.Unmarshal(req.Body, &request); err != nil {
		return Response{
			StatusCode: http.StatusBadRequest,
			Body:       fmt.Sprintf("request parsing error: %s", err),
		}
	}

	key := grantsKey(securableType, fullName)

	defer s.LockUnlock()()

	// Build a map of principals to privileges (using Privilege type directly)
	principalPrivs := make(map[string]map[catalog.Privilege]bool)

	// Load current grants
	for _, assignment := range s.Grants[key] {
		if principalPrivs[assignment.Principal] == nil {
			principalPrivs[assignment.Principal] = make(map[catalog.Privilege]bool)
		}
		for _, privilege := range assignment.Privileges {
			principalPrivs[assignment.Principal][privilege] = true
		}
	}

	// Validate: reject duplicate privileges in Add and Remove for the same principal
	for _, change := range request.Changes {
		addSet := make(map[catalog.Privilege]bool, len(change.Add))
		for _, p := range change.Add {
			addSet[p] = true
		}
		for _, p := range change.Remove {
			if addSet[p] {
				return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE",
					fmt.Sprintf("Duplicate privileges to add and delete for principal %s.", change.Principal))
			}
		}
	}

	// Apply changes
	for _, change := range request.Changes {
		if change.Principal == "" {
			continue
		}
		if principalPrivs[change.Principal] == nil {
			principalPrivs[change.Principal] = make(map[catalog.Privilege]bool)
		}

		// Remove privileges
		for _, privilege := range change.Remove {
			if privilege == catalog.PrivilegeAllPrivileges {
				// Removing ALL_PRIVILEGES clears every privilege it implies, but NOT
				// the ones UC does not include in ALL_PRIVILEGES (MANAGE,
				// READ_METADATA, EXTERNAL_USE_SCHEMA, EXTERNAL_USE_LOCATION). Those
				// are granted independently and survive. See
				// https://docs.databricks.com/aws/en/data-governance/unity-catalog/manage-privileges/privileges
				for p := range principalPrivs[change.Principal] {
					if !notImpliedByAllPrivileges[p] {
						delete(principalPrivs[change.Principal], p)
					}
				}
			} else {
				delete(principalPrivs[change.Principal], privilege)
			}
		}

		// Add privileges
		for _, privilege := range change.Add {
			principalPrivs[change.Principal][privilege] = true
		}
	}

	// Convert back to assignments with sorted privileges
	// Note order of assignments is randomized due to map. This is intentional, azure backend behaves the same way
	// (deco env run -i -n azure-prod-ucws -- go test ./acceptance -run ^TestAccept$/^bundle$/^resources$/^grants$/^schemas$/^out_of_band_principal$/direct -count=10 -failfast -timeout=1h)

	var assignments []catalog.PrivilegeAssignment
	for principal, privs := range principalPrivs {
		if len(privs) == 0 {
			continue
		}

		// Collect and sort privileges directly
		privileges := make([]catalog.Privilege, 0, len(privs))
		for priv := range privs {
			privileges = append(privileges, priv)
		}
		slices.SortFunc(privileges, func(a, b catalog.Privilege) int {
			return strings.Compare(string(a), string(b))
		})

		assignments = append(assignments, catalog.PrivilegeAssignment{
			Principal:  principal,
			Privileges: privileges,
		})
	}

	s.Grants[key] = assignments

	if securableType == "schema" {
		schema, ok := s.Schemas[fullName]
		if ok {
			schema.UpdatedAt = nowMilli()
			schema.UpdatedBy = s.CurrentUser().UserName
			s.Schemas[fullName] = schema
		}
	}

	if request.OmitPermissionsInResponse {
		return Response{Body: catalog.UpdatePermissionsResponse{}}
	}
	return Response{Body: catalog.UpdatePermissionsResponse{PrivilegeAssignments: assignments}}
}

// grantsServerPageLength is the fake's server-configured page length of a grants list, in
// assignments, which caps every page. UC's is larger, but one lets a securable with two
// principals page.
const grantsServerPageLength = 1

// GrantsList pages the securable's assignments, sorted by principal since GrantsUpdate
// stores them in random order.
func (s *FakeWorkspace) GrantsList(req Request, securableType, fullName string) Response {
	defer s.LockUnlock()()

	query := req.URL.Query()
	// UC rejects a negative page size and one from 1 to 149, which might not hold a whole
	// assignment.
	if pageSize, err := strconv.Atoi(query.Get("page_size")); err == nil && (pageSize < 0 || pageSize > 0 && pageSize < 150) {
		return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE",
			"page_size must be 0 or at least 150")
	}

	principal := query.Get("principal")
	var assignments []catalog.PrivilegeAssignment
	for _, assignment := range s.Grants[grantsKey(securableType, fullName)] {
		if principal == "" || assignment.Principal == principal {
			assignments = append(assignments, assignment)
		}
	}
	slices.SortFunc(assignments, func(a, b catalog.PrivilegeAssignment) int {
		return strings.Compare(a.Principal, b.Principal)
	})

	page, nextPageToken, invalid := pageAtOffset(req, assignments, grantsServerPageLength)
	if invalid != nil {
		return *invalid
	}
	return Response{Body: catalog.ListPrivilegeAssignmentsResponse{PrivilegeAssignments: page, NextPageToken: nextPageToken}}
}

func (s *FakeWorkspace) GrantsGet(_ Request, securableType, fullName string) Response {
	defer s.LockUnlock()()

	key := grantsKey(securableType, fullName)
	assignments := s.Grants[key]

	return Response{Body: catalog.GetPermissionsResponse{PrivilegeAssignments: assignments}}
}

// GrantsListEffective mirrors UC, where a securable's effective privileges are the ones
// granted on it and the ones it inherits from the schema and catalog it sits in, each
// inherited one naming the securable that grants it. It answers UC's 404 only for a
// catalog or schema that doesn't exist: the test server doesn't store every kind of
// securable, such as tables, so it looks up neither the others nor a securable's parents.
func (s *FakeWorkspace) GrantsListEffective(req Request, securableType, fullName string) Response {
	switch strings.ToUpper(securableType) {
	case "CATALOG":
		if response := MapGetUC(s, s.Catalogs, fullName, "Catalog"); response.StatusCode != 0 {
			return response
		}
	case "SCHEMA":
		if response := MapGetUC(s, s.Schemas, fullName, "Schema"); response.StatusCode != 0 {
			return response
		}
	}

	// UC rejects a page too short to be sure to hold a whole assignment, as the page_size
	// description in .codegen/cli.json says; this wasn't checked against a workspace.
	if pageSize, err := strconv.Atoi(req.URL.Query().Get("page_size")); err == nil && (pageSize < 0 || pageSize > 0 && pageSize < 150) {
		return Response{
			StatusCode: http.StatusBadRequest,
			Body: map[string]string{
				"error_code": "INVALID_PARAMETER_VALUE",
				"message":    "page_size must be 0 or at least 150",
			},
		}
	}

	defer s.LockUnlock()()

	principal := req.URL.Query().Get("principal")
	privileges := make(map[string][]catalog.EffectivePrivilege)
	addPrivileges := func(key string, inherited catalog.EffectivePrivilege) {
		for _, assignment := range s.Grants[key] {
			if principal != "" && assignment.Principal != principal {
				continue
			}
			for _, privilege := range assignment.Privileges {
				effective := inherited
				effective.Privilege = privilege
				privileges[assignment.Principal] = append(privileges[assignment.Principal], effective)
			}
		}
	}

	addPrivileges(grantsKey(securableType, fullName), catalog.EffectivePrivilege{})
	// UC names have no dots, so a full name of two or three parts names the catalog, and
	// of three parts the schema, that the securable sits in.
	parts := strings.Split(fullName, ".")
	inheritFrom := func(parentType catalog.SecurableType, parentName string) {
		addPrivileges(grantsKey(string(parentType), parentName), catalog.EffectivePrivilege{
			InheritedFromType: parentType,
			InheritedFromName: parentName,
		})
	}
	if len(parts) == 3 {
		inheritFrom(catalog.SecurableTypeSchema, parts[0]+"."+parts[1])
	}
	if len(parts) >= 2 {
		inheritFrom(catalog.SecurableTypeCatalog, parts[0])
	}

	// Sorted so that pages are stable, since GrantsUpdate stores assignments in map order.
	principals := slices.Sorted(maps.Keys(privileges))
	assignments := make([]catalog.EffectivePrivilegeAssignment, 0, len(principals))
	for _, name := range principals {
		assignments = append(assignments, catalog.EffectivePrivilegeAssignment{
			Principal:  name,
			Privileges: privileges[name],
		})
	}

	page, nextPageToken, invalid := pageByOffset(req, assignments, "page_size")
	if invalid != nil {
		return *invalid
	}
	return Response{Body: catalog.ListEffectivePrivilegeAssignmentsResponse{
		EffectivePrivilegeAssignments: page,
		NextPageToken:                 nextPageToken,
	}}
}
