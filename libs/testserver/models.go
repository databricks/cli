package testserver

import (
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/databricks/databricks-sdk-go/service/ml"
)

type registryModel struct {
	ml.Model
	id          string
	lastVersion int
	versions    []*registryVersion
}

// registryJSON calls a registry write handler under the workspace lock.
func registryJSON[T any](handle func(Request, T) any) HandlerFunc {
	return func(req Request) any {
		var body T
		if err := json.Unmarshal(req.Body, &body); err != nil {
			return apiError(400, "MALFORMED_REQUEST", err.Error())
		}
		defer req.Workspace.LockUnlock()()
		return handle(req, body)
	}
}

func registryModelMissing(name string) Response {
	return apiError(404, "RESOURCE_DOES_NOT_EXIST", "Model not found: "+name)
}

func (s *FakeWorkspace) checkModelName(name string) *Response {
	// MLflow rejects an empty name; the fake would otherwise store a model under a key
	// nothing can look up.
	if name == "" {
		resp := apiError(400, "INVALID_PARAMETER_VALUE",
			"Got an invalid name ''. Registered Model names cannot be empty strings.")
		return &resp
	}
	if _, exists := s.ModelRegistryModels[name]; exists {
		resp := apiError(409, "RESOURCE_ALREADY_EXISTS", "Model already exists: "+name)
		return &resp
	}
	return nil
}

func (s *FakeWorkspace) ModelRegistryCreateModel(req Request) any {
	defer s.LockUnlock()()

	var request ml.CreateModelRequest
	if err := json.Unmarshal(req.Body, &request); err != nil {
		return apiError(400, "MALFORMED_REQUEST", err.Error())
	}
	if invalid := s.checkModelName(request.Name); invalid != nil {
		return *invalid
	}

	model := ml.Model{
		Name:        request.Name,
		Description: request.Description,
		Tags:        request.Tags,
	}
	s.ModelRegistryModels[request.Name] = &registryModel{
		Model: model,
		id:    strconv.FormatInt(nextID(), 10),
	}
	return Response{Body: ml.CreateModelResponse{RegisteredModel: &model}}
}

func (s *FakeWorkspace) ModelRegistryUpdateModel(req Request) any {
	defer s.LockUnlock()()

	var request ml.UpdateModelRequest
	if err := json.Unmarshal(req.Body, &request); err != nil {
		return apiError(400, "MALFORMED_REQUEST", err.Error())
	}
	model := s.ModelRegistryModels[request.Name]
	if model == nil {
		return registryModelMissing(request.Name)
	}
	if request.Description != "" || slices.Contains(request.ForceSendFields, "Description") {
		model.Description = request.Description
	}
	return ml.UpdateModelResponse{RegisteredModel: model.snapshot()}
}

func (s *FakeWorkspace) ModelRegistryGetModel(req Request) any {
	defer s.LockUnlock()()

	name := req.URL.Query().Get("name")
	model := s.ModelRegistryModels[name]
	if model == nil {
		return registryModelMissing(name)
	}

	return Response{Body: ml.GetModelResponse{
		RegisteredModelDatabricks: &ml.ModelDatabricks{
			Id:             model.id,
			Name:           model.Name,
			Description:    model.Description,
			Tags:           model.Tags,
			LatestVersions: model.latestVersions(nil),
		},
	}}
}

func (m *registryModel) snapshot() *ml.Model {
	model := m.Model
	model.LatestVersions = m.latestVersions(nil)
	return &model
}

func renameRegistryModel(req Request, body ml.RenameModelRequest) any {
	s := req.Workspace
	model := s.ModelRegistryModels[body.Name]
	if model == nil {
		return registryModelMissing(body.Name)
	}
	if invalid := s.checkModelName(body.NewName); invalid != nil {
		return *invalid
	}
	delete(s.ModelRegistryModels, body.Name)
	s.ModelRegistryModels[body.NewName] = model
	model.Name = body.NewName
	for _, v := range model.versions {
		v.Name = body.NewName
	}
	for id, hook := range s.ModelRegistryWebhooks {
		if hook.ModelName == body.Name {
			hook.ModelName = body.NewName
			s.ModelRegistryWebhooks[id] = hook
		}
	}
	return ml.RenameModelResponse{RegisteredModel: model.snapshot()}
}

func deleteRegistryModel(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()

	name := req.URL.Query().Get("name")
	if s.ModelRegistryModels[name] == nil {
		return registryModelMissing(name)
	}
	delete(s.ModelRegistryModels, name)
	maps.DeleteFunc(s.ModelRegistryWebhooks, func(_ string, hook ml.RegistryWebhook) bool {
		return hook.ModelName == name
	})
	return Response{}
}

func listRegistryModels(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()

	names := slices.Sorted(maps.Keys(s.ModelRegistryModels))
	if filter := req.URL.Query().Get("filter"); filter != "" {
		condition, value, ok := strings.Cut(filter, "'")
		if !ok || !strings.HasSuffix(value, "'") {
			return apiError(400, "INVALID_PARAMETER_VALUE", "Invalid model filter.")
		}
		value = strings.TrimSuffix(value, "'")
		switch strings.TrimSpace(condition) {
		case "name =":
			names = slices.DeleteFunc(names, func(name string) bool {
				return name != value
			})
		case "name LIKE":
			// MLflow treats a name LIKE filter as a substring search.
			pattern := sqlLikePattern("%" + value + "%")
			names = slices.DeleteFunc(names, func(name string) bool {
				return !pattern.MatchString(name)
			})
		default:
			return apiError(400, "INVALID_PARAMETER_VALUE", "Invalid model filter.")
		}
	}
	var models []ml.Model
	for _, name := range names {
		models = append(models, *s.ModelRegistryModels[name].snapshot())
	}
	page, token, invalid := pageByOffset(req, models, "max_results")
	if invalid != nil {
		return *invalid
	}
	return ml.ListModelsResponse{RegisteredModels: page, NextPageToken: token}
}

func setModelTag(req Request, body ml.SetModelTagRequest) any {
	model := req.Workspace.ModelRegistryModels[body.Name]
	if model == nil {
		return registryModelMissing(body.Name)
	}
	tag := ml.ModelTag{Key: body.Key, Value: body.Value}
	model.Tags = mergeByKey(slices.Clone(model.Tags), []ml.ModelTag{tag},
		func(t ml.ModelTag) string { return t.Key })
	return Response{}
}

func deleteRegistryModelTag(req Request) any {
	defer req.Workspace.LockUnlock()()

	q := req.URL.Query()
	model := req.Workspace.ModelRegistryModels[q.Get("name")]
	if model == nil {
		return registryModelMissing(q.Get("name"))
	}
	model.Tags = slices.DeleteFunc(slices.Clone(model.Tags), func(t ml.ModelTag) bool {
		return t.Key == q.Get("key")
	})
	return Response{}
}
