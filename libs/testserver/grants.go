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

// grantsKey lowercases the full name, since UC finds a securable by any case of its name.
func grantsKey(securableType, fullName string) string {
	return strings.ToUpper(securableType) + ":" + strings.ToLower(fullName)
}

// moveGrants re-keys the grants of a renamed securable, which UC keeps. The caller must
// hold the lock.
func (s *FakeWorkspace) moveGrants(securableType, oldFullName, newFullName string) {
	if grants, ok := s.Grants[grantsKey(securableType, oldFullName)]; ok {
		delete(s.Grants, grantsKey(securableType, oldFullName))
		s.Grants[grantsKey(securableType, newFullName)] = grants
	}
}

// childSecurableTypes are the grant securable types of the items that a catalog's or
// schema's rename or forced delete moves or deletes. The other types, such as external
// locations, have no parent, even when their name holds a period.
var childSecurableTypes = map[string]bool{
	"SCHEMA":     true,
	"TABLE":      true,
	"VOLUME":     true,
	"FUNCTION":   true,
	"CONNECTION": true,
	"SECRET":     true,
}

// childGrantUnder reports whether a grants key belongs to a child securable whose
// lowercased full name starts with prefix, and returns its type and full name.
func childGrantUnder(key, prefix string) (string, string, bool) {
	securableType, fullName, _ := strings.Cut(key, ":")
	return securableType, fullName, childSecurableTypes[securableType] && strings.HasPrefix(fullName, prefix)
}

// moveGrantsUnder re-keys the grants of the child securables whose full name starts with
// oldPrefix, such as "main." for a catalog's children, to newPrefix, as UC keeps them when
// it renames their parent. The caller must hold the lock.
func (s *FakeWorkspace) moveGrantsUnder(oldPrefix, newPrefix string) {
	oldPrefix = strings.ToLower(oldPrefix)
	// Collect the keys first: a rename that only changes case maps a key onto itself, which
	// a range over the map could then visit again.
	for _, key := range slices.Collect(maps.Keys(s.Grants)) {
		if securableType, fullName, ok := childGrantUnder(key, oldPrefix); ok {
			grants := s.Grants[key]
			delete(s.Grants, key)
			s.Grants[grantsKey(securableType, newPrefix+fullName[len(oldPrefix):])] = grants
		}
	}
}

// deleteGrantsUnder deletes the grants of the child securables whose full name starts with
// prefix, as moveGrantsUnder matches them, since UC drops them with their parent. The
// caller must hold the lock.
func (s *FakeWorkspace) deleteGrantsUnder(prefix string) {
	for key := range s.Grants {
		if _, _, ok := childGrantUnder(key, strings.ToLower(prefix)); ok {
			delete(s.Grants, key)
		}
	}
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
				return Response{
					StatusCode: http.StatusBadRequest,
					Body: map[string]string{
						"error_code": "INVALID_PARAMETER_VALUE",
						"message":    fmt.Sprintf("Duplicate privileges to add and delete for principal %s.", change.Principal),
					},
				}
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
		return Response{
			StatusCode: http.StatusBadRequest,
			Body: map[string]string{
				"error_code": "INVALID_PARAMETER_VALUE",
				"message":    "page_size must be 0 or at least 150",
			},
		}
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
