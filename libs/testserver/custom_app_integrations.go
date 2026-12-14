package testserver

import (
	"encoding/json"
	"maps"
	"slices"

	"github.com/databricks/databricks-sdk-go/service/oauth2"
)

func (s *FakeWorkspace) CustomAppIntegrationsCreate(req Request) Response {
	defer s.LockUnlock()()

	var request oauth2.CreateCustomAppIntegration
	if err := json.Unmarshal(req.Body, &request); err != nil {
		return invalidParameterValue(err.Error())
	}
	// nextUUID grows with each call, so the IDs sort in the order of creation.
	integration := oauth2.GetCustomAppIntegrationOutput{
		IntegrationId:        nextUUID(),
		ClientId:             nextUUID(),
		Name:                 request.Name,
		Confidential:         request.Confidential,
		RedirectUrls:         request.RedirectUrls,
		Scopes:               request.Scopes,
		TokenAccessPolicy:    request.TokenAccessPolicy,
		UserAuthorizedScopes: request.UserAuthorizedScopes,
	}
	s.CustomAppIntegrations[integration.IntegrationId] = integration
	return Response{Body: oauth2.CreateCustomAppIntegrationOutput{
		IntegrationId: integration.IntegrationId,
		ClientId:      integration.ClientId,
	}}
}

// CustomAppIntegrationsList pages the integrations in the order they were created.
func (s *FakeWorkspace) CustomAppIntegrationsList(req Request) Response {
	defer s.LockUnlock()()

	ids := slices.Sorted(maps.Keys(s.CustomAppIntegrations))
	page, nextPageToken, invalid := pageByOffset(req, ids, "page_size")
	if invalid != nil {
		return *invalid
	}
	resp := oauth2.GetCustomAppIntegrationsOutput{NextPageToken: nextPageToken}
	for _, id := range page {
		resp.Apps = append(resp.Apps, s.CustomAppIntegrations[id])
	}
	return Response{Body: resp}
}
