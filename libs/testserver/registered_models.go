package testserver

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/databricks/databricks-sdk-go/service/catalog"
)

// modelNameBrowseOnly scopes the computed browse_only flag to the browse_only
// drift test, keeping unrelated tests free of it.
const modelNameBrowseOnly = "model_browse_only"

func (s *FakeWorkspace) RegisteredModelsCreate(req Request) Response {
	defer s.LockUnlock()()

	var createRequest catalog.CreateRegisteredModelRequest
	if err := json.Unmarshal(req.Body, &createRequest); err != nil {
		return Response{
			Body:       fmt.Sprintf("internal error: %s", err),
			StatusCode: http.StatusInternalServerError,
		}
	}

	// UC normalizes model names to lowercase.
	createRequest.Name = strings.ToLower(createRequest.Name)
	fullName := createRequest.CatalogName + "." + createRequest.SchemaName + "." + createRequest.Name

	if s.routineOrModelExists(fullName) {
		return registeredModelAlreadyExists(createRequest.Name)
	}

	registeredModel := catalog.RegisteredModelInfo{
		CatalogName:     createRequest.CatalogName,
		Comment:         createRequest.Comment,
		Name:            createRequest.Name,
		SchemaName:      createRequest.SchemaName,
		StorageLocation: createRequest.StorageLocation,
		FullName:        fullName,
		CreatedAt:       nowMilli(),
		CreatedBy:       s.CurrentUser().UserName,
		UpdatedBy:       s.CurrentUser().UserName,
		MetastoreId:     nextUUID(),
		Owner:           s.CurrentUser().UserName,
	}
	registeredModel.UpdatedAt = registeredModel.CreatedAt
	if createRequest.Name == modelNameBrowseOnly {
		// Mirror UC, which computes browse_only and echoes it on GET.
		registeredModel.BrowseOnly = true
	}

	s.RegisteredModels[modelKey(fullName)] = registeredModel
	return Response{
		Body: registeredModel,
	}
}

func (s *FakeWorkspace) RegisteredModelsUpdate(req Request, fullName string) Response {
	defer s.LockUnlock()()

	existing, ok := s.RegisteredModels[modelKey(fullName)]
	if !ok {
		return registeredModelNotFound(fullName)
	}

	fields, errResponse := parseUpdateFields(req.Body)
	if errResponse != nil {
		return *errResponse
	}

	var updateRequest catalog.UpdateRegisteredModelRequest
	if err := json.Unmarshal(req.Body, &updateRequest); err != nil {
		return Response{
			Body:       fmt.Sprintf("internal error: %s", err),
			StatusCode: http.StatusInternalServerError,
		}
	}

	if updateRequest.NewName != "" && updateRequest.Name != "" {
		return Response{
			StatusCode: http.StatusBadRequest,
			Body: map[string]string{
				"error_code": "INVALID_PARAMETER_VALUE",
				"message":    "UpdateRegisteredModel Both new_name and name cannot be specified.",
			},
		}
	}

	// Either field renames the model, so either can name a taken one.
	if newName := cmp.Or(updateRequest.NewName, updateRequest.Name); newName != "" {
		newFullName := existing.CatalogName + "." + existing.SchemaName + "." + strings.ToLower(newName)
		if modelKey(newFullName) != modelKey(fullName) && s.routineOrModelExists(newFullName) {
			return registeredModelAlreadyExists(newName)
		}
	}

	// The update API ignores aliases; they are set through the alias endpoints.
	delete(fields, "aliases")
	applyUpdatedFields(&existing, updateRequest, fields)

	if updateRequest.NewName != "" {
		existing.Name = strings.ToLower(updateRequest.NewName)
	}

	existing.UpdatedAt = nowMilli()
	existing = s.moveRegisteredModel(fullName, existing)
	// The grants API names a model as a function. A rename through new_name or name moves
	// them, and an update that keeps the name leaves them in place.
	s.moveGrants("function", fullName, existing.FullName)
	return Response{
		Body: existing,
	}
}

// moveRegisteredModel stores the model under the full name its catalog, schema and name now give it,
// keeping its versions, as UC does when the model or its parent is renamed.
func (s *FakeWorkspace) moveRegisteredModel(oldFullName string, model catalog.RegisteredModelInfo) catalog.RegisteredModelInfo {
	delete(s.RegisteredModels, modelKey(oldFullName))
	model.FullName = model.CatalogName + "." + model.SchemaName + "." + model.Name
	s.RegisteredModels[modelKey(model.FullName)] = model

	versions, ok := s.RegisteredModelVersions[modelKey(oldFullName)]
	if ok {
		delete(s.RegisteredModelVersions, modelKey(oldFullName))
		s.RegisteredModelVersions[modelKey(model.FullName)] = versions
	}
	return model
}

// RegisteredModelsGet mirrors UC, which lists a model's aliases only when include_aliases is set.
func (s *FakeWorkspace) RegisteredModelsGet(req Request, fullName string) Response {
	defer s.LockUnlock()()

	model, ok := s.RegisteredModels[modelKey(fullName)]
	if !ok {
		return registeredModelNotFound(fullName)
	}
	if req.URL.Query().Get("include_aliases") != "true" {
		model.Aliases = nil
	}
	return Response{
		Body: model,
	}
}

func (s *FakeWorkspace) RegisteredModelsDelete(fullName string) Response {
	defer s.LockUnlock()()

	model, ok := s.RegisteredModels[modelKey(fullName)]
	if !ok {
		return registeredModelNotFound(fullName)
	}
	delete(s.RegisteredModels, modelKey(fullName))
	// The model's versions are deleted with it, so a model created later under the same name starts with none.
	delete(s.RegisteredModelVersions, modelKey(fullName))
	// So are its grants, which the grants API names as a function's.
	delete(s.Grants, grantsKey("function", model.FullName))
	return Response{}
}

// RegisteredModelsCreateVersion registers the model's next version. The MLflow client calls this endpoint of the
// MLflow Unity Catalog registry when registering a model; tests call it to give aliases a version to point at.
func (s *FakeWorkspace) RegisteredModelsCreateVersion(req Request) Response {
	defer s.LockUnlock()()

	var request struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(req.Body, &request); err != nil {
		return Response{
			Body:       fmt.Sprintf("internal error: %s", err),
			StatusCode: http.StatusInternalServerError,
		}
	}
	if _, ok := s.RegisteredModels[modelKey(request.Name)]; !ok {
		return registeredModelNotFound(request.Name)
	}

	s.RegisteredModelVersions[modelKey(request.Name)]++
	return Response{
		Body: map[string]any{
			"model_version": map[string]string{
				"name":    request.Name,
				"version": strconv.Itoa(s.RegisteredModelVersions[modelKey(request.Name)]),
			},
		},
	}
}

// ModelVersionsList pages the versions RegisteredModelsCreateVersion counted, oldest first.
func (s *FakeWorkspace) ModelVersionsList(req Request, fullName string) Response {
	defer s.LockUnlock()()

	model, ok := s.RegisteredModels[modelKey(fullName)]
	if !ok {
		return registeredModelNotFound(fullName)
	}
	var versions []catalog.ModelVersionInfo
	for version := 1; version <= s.RegisteredModelVersions[modelKey(fullName)]; version++ {
		versions = append(versions, catalog.ModelVersionInfo{
			CatalogName: model.CatalogName,
			SchemaName:  model.SchemaName,
			ModelName:   model.Name,
			Version:     version,
			Status:      catalog.ModelVersionInfoStatusReady,
		})
	}

	page, nextPageToken, invalid := pageUCItems(req, versions)
	if invalid != nil {
		return *invalid
	}
	return Response{Body: catalog.ListModelVersionsResponse{ModelVersions: page, NextPageToken: nextPageToken}}
}

func (s *FakeWorkspace) RegisteredModelsSetAlias(req Request, fullName, aliasName string) Response {
	defer s.LockUnlock()()

	model, ok := s.RegisteredModels[modelKey(fullName)]
	if !ok {
		return registeredModelNotFound(fullName)
	}

	var request catalog.SetRegisteredModelAliasRequest
	if err := json.Unmarshal(req.Body, &request); err != nil {
		return Response{
			Body:       fmt.Sprintf("internal error: %s", err),
			StatusCode: http.StatusInternalServerError,
		}
	}

	// An alias can only point at a registered version.
	if request.VersionNum < 1 || request.VersionNum > s.RegisteredModelVersions[modelKey(fullName)] {
		return Response{
			StatusCode: http.StatusNotFound,
			Body: map[string]string{
				"error_code": "RESOURCE_DOES_NOT_EXIST",
				"message":    fmt.Sprintf("Model version %d of registered model %s does not exist.", request.VersionNum, fullName),
			},
		}
	}

	alias := catalog.RegisteredModelAlias{
		AliasName:   aliasName,
		VersionNum:  request.VersionNum,
		Id:          nextUUID(),
		CatalogName: model.CatalogName,
		SchemaName:  model.SchemaName,
		ModelName:   model.Name,
	}

	// Copy rather than edit the stored slice in place: a response being written may still reference it.
	aliases := slices.Clone(model.Aliases)
	if i := slices.IndexFunc(aliases, func(a catalog.RegisteredModelAlias) bool { return a.AliasName == aliasName }); i >= 0 {
		aliases[i] = alias
	} else {
		aliases = append(aliases, alias)
	}
	model.Aliases = aliases
	s.RegisteredModels[modelKey(fullName)] = model
	return Response{
		Body: alias,
	}
}

func (s *FakeWorkspace) RegisteredModelsDeleteAlias(fullName, aliasName string) Response {
	defer s.LockUnlock()()

	model, ok := s.RegisteredModels[modelKey(fullName)]
	if !ok {
		return registeredModelNotFound(fullName)
	}

	model.Aliases = slices.DeleteFunc(slices.Clone(model.Aliases), func(a catalog.RegisteredModelAlias) bool {
		return a.AliasName == aliasName
	})
	s.RegisteredModels[modelKey(fullName)] = model
	return Response{}
}

// modelKey is the key a model is stored under. UC looks a full name up case-insensitively
// (checked on AWS: a model re-keyed as main.s.MyModel is still read at that path).
func modelKey(fullName string) string {
	return strings.ToLower(fullName)
}

// registeredModelAlreadyExists is UC's answer to a create or rename onto a taken name; it names the
// model by its short name (verified on AWS).
func registeredModelAlreadyExists(name string) Response {
	return Response{
		StatusCode: http.StatusBadRequest,
		Body: map[string]string{
			"error_code": "RESOURCE_ALREADY_EXISTS",
			"message":    fmt.Sprintf("Routine or Model '%s' already exists", name),
		},
	}
}

func registeredModelNotFound(fullName string) Response {
	return Response{
		StatusCode: http.StatusNotFound,
		Body: map[string]string{
			"error_code": "RESOURCE_DOES_NOT_EXIST",
			"message":    fmt.Sprintf("Routine or Model '%s' does not exist.", fullName),
		},
	}
}
