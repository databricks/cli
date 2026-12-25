package testserver

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/databricks/databricks-sdk-go/service/oauth2"
)

func createPrincipalSecret(req Request) any {
	var body oauth2.CreateServicePrincipalSecretRequest
	if err := json.Unmarshal(req.Body, &body); err != nil {
		return invalidParameter(err.Error())
	}
	// The service principal secrets API defaults to 730 days.
	lifetime := 730 * 24 * time.Hour
	if body.Lifetime != "" {
		duration, err := time.ParseDuration(body.Lifetime)
		if err != nil || duration <= 0 {
			return invalidParameter("The secret lifetime must be a positive duration.")
		}
		lifetime = duration
	}

	s := req.Workspace
	defer s.LockUnlock()()

	principal := req.Vars["principal"]
	if _, ok := s.scimResources("ServicePrincipals")[principal]; !ok {
		return scimResourceNotFound("ServicePrincipals", principal)
	}
	now := time.UnixMilli(req.nowMilli()).UTC()
	info := oauth2.SecretInfo{
		Id:         req.Workspace.nextUUID(),
		Scopes:     body.Scopes,
		CreateTime: now.Format(time.RFC3339),
		UpdateTime: now.Format(time.RFC3339),
		ExpireTime: now.Add(lifetime).Format(time.RFC3339),
		Status:     "ACTIVE",
	}
	// Only create returns the value. The workspace keeps the metadata for list.
	s.principalSecrets[principal+"/"+info.Id] = info
	return oauth2.CreateServicePrincipalSecretResponse{
		Id:         info.Id,
		CreateTime: info.CreateTime,
		UpdateTime: info.UpdateTime,
		ExpireTime: info.ExpireTime,
		Scopes:     info.Scopes,
		Status:     info.Status,
		Secret:     "fake-" + req.Workspace.nextUUID(),
	}
}

func deletePrincipalSecret(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()

	key := req.Vars["principal"] + "/" + req.Vars["id"]
	if _, ok := s.principalSecrets[key]; !ok {
		return apiError(http.StatusNotFound, "NOT_FOUND", "Secret not found.")
	}
	delete(s.principalSecrets, key)
	return Response{}
}

func listPrincipalSecrets(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()

	principal := req.Vars["principal"]
	if _, ok := s.scimResources("ServicePrincipals")[principal]; !ok {
		return scimResourceNotFound("ServicePrincipals", principal)
	}
	items := listChildren(s.principalSecrets, principal+"/")
	page, next, invalid := pageByOffset(req, items, "page_size")
	if invalid != nil {
		return *invalid
	}
	return oauth2.ListServicePrincipalSecretsResponse{Secrets: page, NextPageToken: next}
}
