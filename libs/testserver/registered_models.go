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
		CreatedAt:       s.nowMilli(),
		CreatedBy:       s.CurrentUser().UserName,
		UpdatedBy:       s.CurrentUser().UserName,
		MetastoreId:     TestMetastore.MetastoreId,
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
		return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE",
			"UpdateRegisteredModel Both new_name and name cannot be specified.")
	}

	// Either field renames the model, so either can name a taken one. UC stores the new name
	// lowercased through either field, as it does a created name (checked on AWS).
	newName := cmp.Or(updateRequest.NewName, updateRequest.Name)
	storedName := strings.ToLower(newName)
	if newName != "" {
		newFullName := existing.CatalogName + "." + existing.SchemaName + "." + storedName
		if modelKey(newFullName) != modelKey(fullName) && s.routineOrModelExists(newFullName) {
			return registeredModelAlreadyExists(newName)
		}
	}

	// The update API ignores aliases; they are set through the alias endpoints.
	delete(fields, "aliases")
	applyUpdatedFields(&existing, updateRequest, fields)

	if newName != "" {
		existing.Name = storedName
	}

	existing.UpdatedAt = s.nowMilli()
	existing = s.moveRegisteredModel(fullName, existing)
	// The grants API names a model as a function. A rename through new_name or name moves
	// them, and an update that keeps the name leaves them in place.
	s.moveGrants("function", fullName, existing.FullName)
	s.changeModelMetadata(fullName, existing.FullName)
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
		// Copy rather than edit the stored versions in place: a response being written may still reference them.
		versions.versions = slices.Clone(versions.versions)
		for i := range versions.versions {
			versions.versions[i].CatalogName = model.CatalogName
			versions.versions[i].SchemaName = model.SchemaName
			versions.versions[i].ModelName = model.Name
		}
		s.RegisteredModelVersions[modelKey(model.FullName)] = versions
	}
	return model
}

func listRegisteredModels(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()

	query := req.URL.Query()
	cat, schema := query.Get("catalog_name"), query.Get("schema_name")
	if (cat == "") != (schema == "") {
		return invalidParameter("Specify catalog_name and schema_name together.")
	}
	page, next, invalid := pageUC(req, s.RegisteredModels,
		func(m catalog.RegisteredModelInfo) bool {
			return (cat == "" || inUCSchema(m.CatalogName, m.SchemaName, cat, schema)) &&
				(!m.BrowseOnly || query.Get("include_browse") == "true")
		})
	if invalid != nil {
		return *invalid
	}
	// UC includes aliases only on a get that requests them. List has no such option.
	for i := range page {
		page[i].Aliases = nil
	}
	return catalog.ListRegisteredModelsResponse{
		RegisteredModels: page,
		NextPageToken:    next,
	}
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
	s.changeModelMetadata(model.FullName, "")
	return Response{}
}

// RegisteredModelsCreateVersion registers the model's next version. The MLflow client calls this endpoint of the
// MLflow Unity Catalog registry when registering a model; tests call it to give aliases a version to point at.
func (s *FakeWorkspace) RegisteredModelsCreateVersion(req Request) Response {
	defer s.LockUnlock()()

	var request struct {
		Name   string `json:"name"`
		Source string `json:"source"`
	}
	if err := json.Unmarshal(req.Body, &request); err != nil {
		return Response{
			Body:       fmt.Sprintf("internal error: %s", err),
			StatusCode: http.StatusInternalServerError,
		}
	}
	model, ok := s.RegisteredModels[modelKey(request.Name)]
	if !ok {
		return registeredModelNotFound(request.Name)
	}

	versions := s.RegisteredModelVersions[modelKey(request.Name)]
	versions.last++
	if versions.modelID == "" {
		versions.modelID = s.nextUUID()
	}
	version := catalog.ModelVersionInfo{
		CatalogName: model.CatalogName,
		SchemaName:  model.SchemaName,
		ModelName:   model.Name,
		Version:     versions.last,
		Source:      request.Source,
		// A version stays pending until the MLflow client uploads its files and finalizes it, which no test does.
		Status:      catalog.ModelVersionInfoStatusPendingRegistration,
		Id:          s.nextUUID(),
		MetastoreId: TestMetastore.MetastoreId,
		CreatedAt:   s.nowMilli(),
		CreatedBy:   s.CurrentUser().UserName,
		UpdatedBy:   s.CurrentUser().UserName,
	}
	version.UpdatedAt = version.CreatedAt
	// UC roots the model at its schema's or catalog's storage root when one is set; like
	// volumes, the fake models only the metastore root.
	version.StorageLocation = fmt.Sprintf("s3://%s/metastore/%s/models/%s/versions/%s", testMetastoreName, TestMetastore.MetastoreId, versions.modelID, version.Id)
	versions.versions = append(versions.versions, version)
	s.RegisteredModelVersions[modelKey(request.Name)] = versions

	return Response{
		Body: map[string]any{
			"model_version": map[string]string{
				"name":    request.Name,
				"version": strconv.Itoa(version.Version),
			},
		},
	}
}

// ModelVersionsList pages the model's versions, oldest first. UC lists no aliases here.
func (s *FakeWorkspace) ModelVersionsList(req Request, fullName string) Response {
	defer s.LockUnlock()()

	if _, ok := s.RegisteredModels[modelKey(fullName)]; !ok {
		return registeredModelNotFound(fullName)
	}
	page, nextPageToken, invalid := pageUCItems(req, s.RegisteredModelVersions[modelKey(fullName)].versions)
	if invalid != nil {
		return *invalid
	}
	return Response{Body: catalog.ListModelVersionsResponse{ModelVersions: page, NextPageToken: nextPageToken}}
}

// ModelVersionsGet mirrors UC, which lists the version's aliases only when include_aliases is set.
func (s *FakeWorkspace) ModelVersionsGet(req Request, fullName, version string) Response {
	defer s.LockUnlock()()

	i, errResponse := s.modelVersionIndex(fullName, version)
	if errResponse != nil {
		return *errResponse
	}
	return Response{Body: s.withVersionAliases(req, fullName, s.RegisteredModelVersions[modelKey(fullName)].versions[i])}
}

// ModelVersionsGetByAlias mirrors UC, which lists the version's aliases only when include_aliases is set.
func (s *FakeWorkspace) ModelVersionsGetByAlias(req Request, fullName, aliasName string) Response {
	defer s.LockUnlock()()

	model, ok := s.RegisteredModels[modelKey(fullName)]
	if !ok {
		return registeredModelNotFound(fullName)
	}
	j := slices.IndexFunc(model.Aliases, func(a catalog.RegisteredModelAlias) bool { return a.AliasName == aliasName })
	if j < 0 {
		return registeredModelAliasNotFound(aliasName)
	}
	i, errResponse := s.modelVersionIndex(fullName, strconv.Itoa(model.Aliases[j].VersionNum))
	if errResponse != nil {
		return *errResponse
	}
	return Response{Body: s.withVersionAliases(req, fullName, s.RegisteredModelVersions[modelKey(fullName)].versions[i])}
}

// ModelVersionsUpdate mirrors UC, which updates only a version's comment and ignores the other fields. A payload
// without a comment sets the version's comment to the model's, and only a change stamps updated_at and updated_by.
func (s *FakeWorkspace) ModelVersionsUpdate(req Request, fullName, version string) Response {
	defer s.LockUnlock()()

	i, errResponse := s.modelVersionIndex(fullName, version)
	if errResponse != nil {
		return *errResponse
	}
	fields, errResponse := parseUCUpdate(req.Body, "UpdateModelVersion")
	if errResponse != nil {
		return *errResponse
	}
	var request catalog.UpdateModelVersionRequest
	if err := json.Unmarshal(req.Body, &request); err != nil {
		return Response{
			Body:       fmt.Sprintf("internal error: %s", err),
			StatusCode: http.StatusInternalServerError,
		}
	}

	versions := s.RegisteredModelVersions[modelKey(fullName)]
	comment := s.RegisteredModels[modelKey(fullName)].Comment
	if value, ok := fields["comment"]; ok && string(value) != "null" {
		comment = request.Comment
	}
	if comment == versions.versions[i].Comment {
		return Response{Body: versions.versions[i]}
	}

	// Copy rather than edit the stored versions in place: a response being written may still reference them.
	versions.versions = slices.Clone(versions.versions)
	updated := &versions.versions[i]
	updated.Comment = comment
	updated.UpdatedAt = s.nowMilli()
	updated.UpdatedBy = s.CurrentUser().UserName
	s.RegisteredModelVersions[modelKey(fullName)] = versions
	return Response{Body: *updated}
}

// ModelVersionsDelete also deletes the aliases that point at the version, which is assumed and not checked
// against UC.
func (s *FakeWorkspace) ModelVersionsDelete(fullName, version string) Response {
	defer s.LockUnlock()()

	i, errResponse := s.modelVersionIndex(fullName, version)
	if errResponse != nil {
		return *errResponse
	}
	versions := s.RegisteredModelVersions[modelKey(fullName)]
	deleted := versions.versions[i].Version
	versions.versions = slices.Delete(slices.Clone(versions.versions), i, i+1)
	s.RegisteredModelVersions[modelKey(fullName)] = versions

	model := s.RegisteredModels[modelKey(fullName)]
	model.Aliases = slices.DeleteFunc(slices.Clone(model.Aliases), func(a catalog.RegisteredModelAlias) bool {
		return a.VersionNum == deleted
	})
	s.RegisteredModels[modelKey(fullName)] = model
	return Response{}
}

// modelVersionIndex finds the model's version in its stored versions, answering UC's 404 when the model or the
// version doesn't exist. The caller must hold the lock.
func (s *FakeWorkspace) modelVersionIndex(fullName, version string) (int, *Response) {
	if _, ok := s.RegisteredModels[modelKey(fullName)]; !ok {
		response := registeredModelNotFound(fullName)
		return 0, &response
	}
	number, err := strconv.Atoi(version)
	if err != nil {
		return 0, &Response{StatusCode: http.StatusBadRequest, Body: fmt.Sprintf("invalid version: %s", err)}
	}
	i := slices.IndexFunc(s.RegisteredModelVersions[modelKey(fullName)].versions, func(v catalog.ModelVersionInfo) bool {
		return v.Version == number
	})
	if i < 0 {
		response := modelVersionNotFound(number)
		return 0, &response
	}
	return i, nil
}

// withVersionAliases adds the model's aliases that point at the version when the request sets include_aliases.
// UC gives each alias here only its name, version and ID. The caller must hold the lock.
func (s *FakeWorkspace) withVersionAliases(req Request, fullName string, version catalog.ModelVersionInfo) catalog.ModelVersionInfo {
	if req.URL.Query().Get("include_aliases") != "true" {
		return version
	}
	for _, alias := range s.RegisteredModels[modelKey(fullName)].Aliases {
		if alias.VersionNum == version.Version {
			version.Aliases = append(version.Aliases, catalog.RegisteredModelAlias{
				AliasName:  alias.AliasName,
				VersionNum: alias.VersionNum,
				Id:         alias.Id,
			})
		}
	}
	return version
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
	if !slices.ContainsFunc(s.RegisteredModelVersions[modelKey(fullName)].versions, func(v catalog.ModelVersionInfo) bool {
		return v.Version == request.VersionNum
	}) {
		return apiError(http.StatusNotFound, "RESOURCE_DOES_NOT_EXIST",
			fmt.Sprintf("Model version %d of registered model %s does not exist.", request.VersionNum, fullName))
	}

	alias := catalog.RegisteredModelAlias{
		AliasName:   aliasName,
		VersionNum:  request.VersionNum,
		Id:          s.nextUUID(),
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
	return apiError(http.StatusBadRequest, "RESOURCE_ALREADY_EXISTS",
		fmt.Sprintf("Routine or Model '%s' already exists", name))
}

func registeredModelNotFound(fullName string) Response {
	return apiError(http.StatusNotFound, "RESOURCE_DOES_NOT_EXIST",
		fmt.Sprintf("Routine or Model '%s' does not exist.", fullName))
}

func modelVersionNotFound(version int) Response {
	return apiError(http.StatusNotFound, "NOT_FOUND", fmt.Sprintf("Model version '%d' does not exist.", version))
}

func registeredModelAliasNotFound(aliasName string) Response {
	return apiError(http.StatusNotFound, "RESOURCE_DOES_NOT_EXIST",
		fmt.Sprintf("Registered Model Alias '%s' does not exist.", aliasName))
}

// registeredModelVersions holds the versions registered on one model.
type registeredModelVersions struct {
	// versions holds the model's versions that weren't deleted, oldest first.
	versions []catalog.ModelVersionInfo
	// last is the newest version number given out, deleted versions included: UC never gives a number out twice.
	last int
	// modelID stands in for the UUID that UC keys the model's storage location by.
	modelID string
}
