package testserver

import (
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strconv"

	"github.com/databricks/databricks-sdk-go/service/oauth2"
)

func (s *FakeWorkspace) CustomAppIntegrationsCreate(req Request) Response {
	defer s.LockUnlock()()

	var request oauth2.CreateCustomAppIntegration
	if err := json.Unmarshal(req.Body, &request); err != nil {
		return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", err.Error())
	}
	creator := s.CurrentUser()
	createdBy, _ := strconv.ParseInt(creator.Id, 10, 64)
	// nextUUID grows with each call, so the IDs sort in the order of creation.
	integration := oauth2.GetCustomAppIntegrationOutput{
		IntegrationId:        s.nextUUID(),
		ClientId:             s.nextUUID(),
		Name:                 request.Name,
		Confidential:         request.Confidential,
		RedirectUrls:         request.RedirectUrls,
		Scopes:               request.Scopes,
		TokenAccessPolicy:    request.TokenAccessPolicy,
		UserAuthorizedScopes: request.UserAuthorizedScopes,
		CreateTime:           s.nextTimestamp(),
		CreatedBy:            createdBy,
		CreatorUsername:      creator.UserName,
	}
	s.CustomAppIntegrations[integration.IntegrationId] = integration
	resp := oauth2.CreateCustomAppIntegrationOutput{
		IntegrationId: integration.IntegrationId,
		ClientId:      integration.ClientId,
	}
	// Only a confidential client authenticates with a secret, which the API returns once,
	// on create.
	if request.Confidential {
		resp.ClientSecret = s.nextUUID()
	}
	return Response{Body: resp}
}

// CustomAppIntegrationsList pages the integrations in the order they were created. Each
// holds its creator's username only when the request sets include_creator_username.
func (s *FakeWorkspace) CustomAppIntegrationsList(req Request) Response {
	defer s.LockUnlock()()

	ids := slices.Sorted(maps.Keys(s.CustomAppIntegrations))
	page, nextPageToken, invalid := pageByOffset(req, ids, "page_size")
	if invalid != nil {
		return *invalid
	}
	includeCreatorUsername := req.URL.Query().Get("include_creator_username") == "true"
	resp := oauth2.GetCustomAppIntegrationsOutput{NextPageToken: nextPageToken}
	for _, id := range page {
		integration := s.CustomAppIntegrations[id]
		if !includeCreatorUsername {
			integration.CreatorUsername = ""
		}
		resp.Apps = append(resp.Apps, integration)
	}
	return Response{Body: resp}
}
