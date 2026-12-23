package testserver

import (
	"encoding/json"
	"strings"

	"github.com/databricks/databricks-sdk-go/service/catalog"
)

func updateAccessDestinations(req Request) any {
	var body catalog.AccessRequestDestinations
	if err := json.Unmarshal(req.Body, &body); err != nil {
		return invalidParameter(err.Error())
	}
	for _, d := range body.Destinations {
		if d.DestinationId == "" || d.DestinationType == "" || d.SpecialDestination != "" {
			return invalidParameter("Specify a destination ID and type.")
		}
		if d.DestinationType == catalog.DestinationTypeUrl && len(body.Destinations) > 1 {
			return invalidParameter("A URL must be the only destination.")
		}
	}

	s := req.Workspace
	defer s.LockUnlock()()

	target := body.Securable
	if missing := s.checkSecurable(target.Type, target.FullName); missing != nil {
		return *missing
	}
	// The API replaces all direct destinations regardless of the update mask.
	key := grantsKey(string(target.Type), target.FullName)
	if len(body.Destinations) == 0 {
		delete(s.accessDestinations, key)
	} else {
		s.accessDestinations[key] = body.Destinations
	}
	return s.destinationsFor(target)
}

func getAccessDestinations(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()

	target := requestSecurable(req)
	if missing := s.checkSecurable(target.Type, target.FullName); missing != nil {
		return *missing
	}
	return s.destinationsFor(target)
}

func (s *FakeWorkspace) destinationsFor(
	target catalog.Securable,
) catalog.AccessRequestDestinations {
	result := catalog.AccessRequestDestinations{
		Securable:     target,
		SecurableType: string(target.Type),
		FullName:      target.FullName,
	}
	for _, scope := range securableHierarchy(target) {
		key := grantsKey(string(scope.Type), scope.FullName)
		if destinations, ok := s.accessDestinations[key]; ok {
			result.Destinations = destinations
			result.DestinationSourceSecurable = &scope
			break
		}
		if scope.Type == catalog.SecurableTypeCatalog {
			owner := s.Catalogs[strings.ToLower(scope.FullName)].Owner
			if owner != "" {
				result.Destinations = []catalog.NotificationDestination{{
					DestinationType:    catalog.DestinationTypeEmail,
					DestinationId:      owner,
					SpecialDestination: catalog.SpecialDestinationSpecialDestinationCatalogOwner,
				}}
				result.DestinationSourceSecurable = &scope
				break
			}
		}
	}
	return result
}

func batchCreateAccessRequests(req Request) any {
	var body catalog.BatchCreateAccessRequestsRequest
	if err := json.Unmarshal(req.Body, &body); err != nil {
		return invalidParameter(err.Error())
	}
	if len(body.Requests) == 0 || len(body.Requests) > 30 {
		return invalidParameter("Specify between 1 and 30 access requests.")
	}
	s := req.Workspace
	defer s.LockUnlock()()

	var batch catalog.BatchCreateAccessRequestsResponse
	principals := make(map[string]bool)
	for _, request := range body.Requests {
		principal := request.BehalfOf
		if principal == nil {
			kind := catalog.PrincipalTypeUserPrincipal
			if s.isServicePrincipal {
				kind = catalog.PrincipalTypeServicePrincipal
			}
			principal = &catalog.Principal{
				Id:            s.CurrentUser().Id,
				PrincipalType: kind,
			}
		}
		if principals[principal.Id] {
			return invalidParameter("Principals must be unique within a batch.")
		}
		principals[principal.Id] = true
		if len(request.SecurablePermissions) == 0 || len(request.SecurablePermissions) > 30 {
			return invalidParameter("Specify between 1 and 30 securables per principal.")
		}
		response := catalog.CreateAccessRequestResponse{BehalfOf: principal}
		seen := make(map[string]bool)
		for _, entry := range request.SecurablePermissions {
			target := entry.Securable
			if target == nil || len(entry.Permissions) == 0 {
				return invalidParameter("Specify a securable and its permissions.")
			}
			if missing := s.checkSecurable(target.Type, target.FullName); missing != nil {
				return *missing
			}
			key := grantsKey(string(target.Type), target.FullName)
			if seen[key] {
				return invalidParameter("Securables must be unique per principal.")
			}
			seen[key] = true
			response.RequestDestinations = append(response.RequestDestinations,
				s.destinationsFor(*target))
		}
		batch.Responses = append(batch.Responses, response)
	}
	return batch
}
