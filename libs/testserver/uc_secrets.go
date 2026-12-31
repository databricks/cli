package testserver

import (
	"encoding/json"
	"fmt"
	"strings"

	sdktime "github.com/databricks/databricks-sdk-go/common/types/time"
	"github.com/databricks/databricks-sdk-go/service/catalog"
)

// SecretsUcCreateSecret handles POST /api/2.1/unity-catalog/secrets
func (s *FakeWorkspace) SecretsUcCreateSecret(req Request) Response {
	defer s.LockUnlock()()

	// The API accepts flat fields, not wrapped in a "secret" object
	var inputSecret catalog.Secret
	if err := json.Unmarshal(req.Body, &inputSecret); err != nil {
		return Response{
			StatusCode: 400,
			Body:       map[string]string{"message": fmt.Sprintf("Failed to parse request: %s", err)},
		}
	}

	if s.UCSecrets == nil {
		s.UCSecrets = make(map[string]catalog.Secret)
	}

	fullName := fmt.Sprintf("%s.%s.%s",
		inputSecret.CatalogName,
		inputSecret.SchemaName,
		inputSecret.Name)

	// UC answers 409 ALREADY_EXISTS (verified on AWS, Azure and GCP).
	if _, exists := s.UCSecrets[fullName]; exists {
		return Response{
			StatusCode: 409,
			Body: map[string]any{
				"error_code": "ALREADY_EXISTS",
				"message":    fmt.Sprintf("Secret '%s' already exists", fullName),
			},
		}
	}

	now := sdktime.New(s.now())
	secret := catalog.Secret{
		CatalogName:    inputSecret.CatalogName,
		SchemaName:     inputSecret.SchemaName,
		Name:           inputSecret.Name,
		FullName:       fullName,
		Value:          inputSecret.Value,
		EffectiveValue: inputSecret.Value,
		Comment:        inputSecret.Comment,
		Owner:          inputSecret.Owner,
		ExpireTime:     inputSecret.ExpireTime,
		CreateTime:     now,
		UpdateTime:     now,
		CreatedBy:      s.CurrentUser().UserName,
		UpdatedBy:      s.CurrentUser().UserName,
		EffectiveOwner: inputSecret.Owner,
		MetastoreId:    TestMetastore.MetastoreId,
	}

	if secret.Owner == "" {
		secret.Owner = s.CurrentUser().UserName
		secret.EffectiveOwner = s.CurrentUser().UserName
	}

	s.UCSecrets[fullName] = secret

	return Response{
		Body: secret,
	}
}

// SecretsUcGetSecret handles GET /api/2.1/unity-catalog/secrets/{full_name}
func (s *FakeWorkspace) SecretsUcGetSecret(req Request) Response {
	defer s.LockUnlock()()

	// Extract full_name from path parameter
	fullName := req.Vars["full_name"]
	if fullName == "" {
		// Fallback: extract from path
		parts := strings.Split(req.URL.Path, "/")
		if len(parts) >= 6 {
			fullName = parts[5]
		}
	}

	secret, exists := s.UCSecrets[fullName]
	if !exists {
		return Response{
			StatusCode: 404,
			Body: map[string]any{
				"error_code": "RESOURCE_DOES_NOT_EXIST",
				"message":    fmt.Sprintf("Secret '%s' does not exist.", fullName),
			},
		}
	}

	// Only an explicit request exposes the current value, via effective_value.
	secret.EffectiveValue = ""
	if req.URL.Query().Get("include_value") == "true" {
		secret.EffectiveValue = secret.Value
	}
	secret.Value = ""
	return Response{Body: secret}
}

// SecretsUcUpdateSecret handles PATCH /api/2.1/unity-catalog/secrets/{full_name}
func (s *FakeWorkspace) SecretsUcUpdateSecret(req Request) Response {
	defer s.LockUnlock()()

	// Extract full_name from path parameter
	fullName := req.Vars["full_name"]
	if fullName == "" {
		// Fallback: extract from path
		parts := strings.Split(req.URL.Path, "/")
		if len(parts) >= 6 {
			fullName = parts[5]
		}
	}

	// The API accepts flat fields
	var updateSecret catalog.Secret
	if err := json.Unmarshal(req.Body, &updateSecret); err != nil {
		return Response{
			StatusCode: 400,
			Body:       map[string]string{"message": fmt.Sprintf("Failed to parse request: %s", err)},
		}
	}

	// Which fields the caller actually sent, so an explicit "comment": "" (the CLI force-sends it
	// under update_mask=*) clears the value instead of being treated as "not provided".
	fields, _ := parseUpdateFields(req.Body)

	secret, exists := s.UCSecrets[fullName]
	if !exists {
		return Response{
			StatusCode: 404,
			Body: map[string]any{
				"error_code": "RESOURCE_DOES_NOT_EXIST",
				"message":    fmt.Sprintf("Secret '%s' does not exist.", fullName),
			},
		}
	}

	// Update fields based on update mask
	if updateSecret.Value != "" {
		secret.Value = updateSecret.Value
	}
	if _, ok := fields["comment"]; ok {
		secret.Comment = updateSecret.Comment
	}
	if updateSecret.Owner != "" {
		secret.Owner = updateSecret.Owner
		secret.EffectiveOwner = updateSecret.Owner
	}
	// Verified against a real workspace: even with update_mask=*, an absent
	// expire_time leaves the existing one in place rather than clearing it, so a
	// removal never takes effect and the next plan asks for it again.
	if updateSecret.ExpireTime != nil {
		secret.ExpireTime = updateSecret.ExpireTime
	}

	secret.UpdateTime = sdktime.New(s.now())
	secret.UpdatedBy = s.CurrentUser().UserName

	s.UCSecrets[fullName] = secret

	return Response{
		Body: secret,
	}
}

// SecretsUcDeleteSecret handles DELETE /api/2.1/unity-catalog/secrets/{full_name}
func (s *FakeWorkspace) SecretsUcDeleteSecret(req Request) Response {
	defer s.LockUnlock()()

	// Extract full_name from path parameter
	fullName := req.Vars["full_name"]
	if fullName == "" {
		// Fallback: extract from path
		parts := strings.Split(req.URL.Path, "/")
		if len(parts) >= 6 {
			fullName = parts[5]
		}
	}

	if _, exists := s.UCSecrets[fullName]; !exists {
		return Response{
			StatusCode: 404,
			Body: map[string]any{
				"error_code": "RESOURCE_DOES_NOT_EXIST",
				"message":    fmt.Sprintf("Secret '%s' does not exist.", fullName),
			},
		}
	}

	delete(s.UCSecrets, fullName)
	// UC drops a securable's grants with it, so a recreated secret starts without them.
	delete(s.Grants, grantsKey("secret", fullName))

	return Response{}
}

func (s *FakeWorkspace) secretsUcList(req Request) Response {
	defer s.LockUnlock()()

	query := req.URL.Query()
	cat, schema := query.Get("catalog_name"), query.Get("schema_name")
	if (cat == "") != (schema == "") {
		return apiError(400, "INVALID_PARAMETER_VALUE",
			"Specify catalog_name and schema_name together.")
	}
	var secrets []catalog.Secret
	for _, secret := range listChildren(s.UCSecrets, "") {
		if cat != "" && !inUCSchema(secret.CatalogName, secret.SchemaName, cat, schema) {
			continue
		}
		secret.Value = ""
		secret.EffectiveValue = ""
		secrets = append(secrets, secret)
	}
	page, next, err := pageByOffset(req, secrets, "page_size")
	if err != nil {
		return *err
	}
	return Response{Body: catalog.ListSecretsResponse{
		Secrets:       page,
		NextPageToken: next,
	}}
}
