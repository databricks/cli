package testserver

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/databricks/databricks-sdk-go/service/ml"
)

type registryVersion struct {
	ml.ModelVersion
	requests []ml.Activity
	comments map[string]ml.CommentObject
}

func (s *FakeWorkspace) registryVersion(
	name, number string,
) (*registryVersion, *Response) {
	model := s.ModelRegistryModels[name]
	if model == nil {
		resp := registryModelMissing(name)
		return nil, &resp
	}
	for _, v := range model.versions {
		if v.Version == number {
			return v, nil
		}
	}
	resp := apiError(404, "RESOURCE_DOES_NOT_EXIST",
		"Model version not found: "+name+" version "+number)
	return nil, &resp
}

func (s *FakeWorkspace) versionFromQuery(req Request) (*registryVersion, *Response) {
	q := req.URL.Query()
	return s.registryVersion(q.Get("name"), q.Get("version"))
}

func createRegistryVersion(req Request, body ml.CreateModelVersionRequest) any {
	model := req.Workspace.ModelRegistryModels[body.Name]
	if model == nil {
		return registryModelMissing(body.Name)
	}
	if body.Source == "" {
		return apiError(400, "INVALID_PARAMETER_VALUE", "A model source is required.")
	}

	// Deleting a version never makes its number available again.
	model.lastVersion++
	version := ml.ModelVersion{
		Name:         body.Name,
		Version:      strconv.Itoa(model.lastVersion),
		Source:       body.Source,
		RunId:        body.RunId,
		RunLink:      body.RunLink,
		Description:  body.Description,
		Tags:         body.Tags,
		CurrentStage: "None",
		Status:       ml.ModelVersionStatusReady,
	}
	model.versions = append(model.versions, &registryVersion{
		ModelVersion: version,
		comments:     make(map[string]ml.CommentObject),
	})
	return ml.CreateModelVersionResponse{ModelVersion: &version}
}

func getRegistryVersion(req Request) any {
	defer req.Workspace.LockUnlock()()

	v, missing := req.Workspace.versionFromQuery(req)
	if missing != nil {
		return *missing
	}
	version := v.ModelVersion
	return ml.GetModelVersionResponse{ModelVersion: &version}
}

func getVersionDownloadURI(req Request) any {
	defer req.Workspace.LockUnlock()()

	v, missing := req.Workspace.versionFromQuery(req)
	if missing != nil {
		return *missing
	}
	return ml.GetModelVersionDownloadUriResponse{ArtifactUri: v.Source}
}

func updateRegistryVersion(req Request, body ml.UpdateModelVersionRequest) any {
	v, missing := req.Workspace.registryVersion(body.Name, body.Version)
	if missing != nil {
		return *missing
	}
	if body.Description != "" || slices.Contains(body.ForceSendFields, "Description") {
		v.Description = body.Description
	}
	version := v.ModelVersion
	return ml.UpdateModelVersionResponse{ModelVersion: &version}
}

func deleteRegistryVersion(req Request) any {
	defer req.Workspace.LockUnlock()()

	v, missing := req.Workspace.versionFromQuery(req)
	if missing != nil {
		return *missing
	}
	model := req.Workspace.ModelRegistryModels[v.Name]
	i := slices.Index(model.versions, v)
	model.versions = slices.Delete(model.versions, i, i+1)
	return Response{}
}

func setModelVersionTag(req Request, body ml.SetModelVersionTagRequest) any {
	v, missing := req.Workspace.registryVersion(body.Name, body.Version)
	if missing != nil {
		return *missing
	}
	tag := ml.ModelVersionTag{Key: body.Key, Value: body.Value}
	v.Tags = mergeByKey(slices.Clone(v.Tags), []ml.ModelVersionTag{tag},
		func(t ml.ModelVersionTag) string { return t.Key })
	return Response{}
}

func deleteModelVersionTag(req Request) any {
	defer req.Workspace.LockUnlock()()

	v, missing := req.Workspace.versionFromQuery(req)
	if missing != nil {
		return *missing
	}
	key := req.URL.Query().Get("key")
	v.Tags = slices.DeleteFunc(slices.Clone(v.Tags), func(t ml.ModelVersionTag) bool {
		return t.Key == key
	})
	return Response{}
}

func (m *registryModel) latestVersions(stages []string) []ml.ModelVersion {
	var versions []ml.ModelVersion
	seen := make(map[string]bool)
	for _, v := range slices.Backward(m.versions) {
		if seen[v.CurrentStage] {
			continue
		}
		if len(stages) > 0 && !slices.Contains(stages, v.CurrentStage) {
			continue
		}
		seen[v.CurrentStage] = true
		versions = append(versions, v.ModelVersion)
	}
	return versions
}

func latestModelVersions(req Request, body ml.GetLatestVersionsRequest) any {
	model := req.Workspace.ModelRegistryModels[body.Name]
	if model == nil {
		return registryModelMissing(body.Name)
	}
	return ml.GetLatestVersionsResponse{ModelVersions: model.latestVersions(body.Stages)}
}

func searchRegistryVersions(req Request) any {
	defer req.Workspace.LockUnlock()()

	filter := req.URL.Query().Get("filter")
	field, value, ok := strings.Cut(filter, "=")
	field = strings.TrimSpace(field)
	value = strings.TrimSpace(value)
	if !ok || len(value) < 2 || value[0] != '\'' || value[len(value)-1] != '\'' ||
		(field != "name" && field != "source" && field != "run_id") {
		return apiError(400, "INVALID_PARAMETER_VALUE",
			"Expected a filter on name, source or run_id.")
	}
	value = value[1 : len(value)-1]
	var versions []ml.ModelVersion
	models := req.Workspace.ModelRegistryModels
	for _, name := range slices.Sorted(maps.Keys(models)) {
		for _, v := range slices.Backward(models[name].versions) {
			if field == "name" && name == value || field == "source" && v.Source == value ||
				field == "run_id" && v.RunId == value {
				versions = append(versions, v.ModelVersion)
			}
		}
	}
	page, token, invalid := pageByOffset(req, versions, "max_results")
	if invalid != nil {
		return *invalid
	}
	return ml.SearchModelVersionsResponse{ModelVersions: page, NextPageToken: token}
}
