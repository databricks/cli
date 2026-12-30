package testserver

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/databricks/databricks-sdk-go/service/ml"
)

func addModelRegistryHandlers(server *Server) {
	const models = mlflowPath + "registered-models/"
	server.Handle("POST", models+"create", mlflowJSON(createRegistryModel))
	server.Handle("GET", mlflowPath+"databricks/registered-models/get",
		mlflowHandler(getRegistryModel))
	server.Handle("PATCH", models+"update", mlflowJSON(updateRegistryModel))
	server.Handle("DELETE", models+"delete", mlflowHandler(deleteRegistryModel))
	server.Handle("POST", models+"rename", mlflowJSON(renameRegistryModel))
	server.Handle("GET", models+"list", mlflowHandler(listRegistryModels))
	server.Handle("GET", models+"search", mlflowHandler(listRegistryModels))
	server.Handle("POST", models+"set-tag", mlflowJSON(setModelTag))
	server.Handle("DELETE", models+"delete-tag", mlflowHandler(deleteRegistryModelTag))
	server.Handle("POST", models+"get-latest-versions", mlflowJSON(latestModelVersions))

	const versions = mlflowPath + "model-versions/"
	server.Handle("POST", versions+"create", mlflowJSON(createRegistryVersion))
	server.Handle("GET", versions+"get", mlflowHandler(getRegistryVersion))
	server.Handle("GET", versions+"get-download-uri", mlflowHandler(getVersionDownloadURI))
	server.Handle("GET", versions+"search", mlflowHandler(searchRegistryVersions))
	server.Handle("PATCH", versions+"update", mlflowJSON(updateRegistryVersion))
	server.Handle("DELETE", versions+"delete", mlflowHandler(deleteRegistryVersion))
	server.Handle("POST", versions+"set-tag", mlflowJSON(setModelVersionTag))
	server.Handle("DELETE", versions+"delete-tag", mlflowHandler(deleteModelVersionTag))
	server.Handle("POST", mlflowPath+"databricks/model-versions/transition-stage",
		mlflowJSON(transitionStage))

	const transitions = mlflowPath + "transition-requests/"
	server.Handle("POST", transitions+"create", mlflowJSON(createTransitionRequest))
	server.Handle("GET", transitions+"list", mlflowHandler(listTransitionRequests))
	server.Handle("POST", transitions+"approve", mlflowJSON(approveTransitionRequest))
	server.Handle("POST", transitions+"reject", mlflowJSON(rejectTransitionRequest))
	server.Handle("DELETE", transitions+"delete", mlflowHandler(deleteTransitionRequest))

	server.Handle("POST", mlflowPath+"comments/create", mlflowJSON(createModelComment))
	server.Handle("PATCH", mlflowPath+"comments/update", mlflowJSON(updateModelComment))
	server.Handle("DELETE", mlflowPath+"comments/delete", mlflowHandler(deleteModelComment))

	const webhooks = mlflowPath + "registry-webhooks/"
	server.Handle("POST", webhooks+"create", mlflowJSON(createRegistryWebhook))
	server.Handle("GET", webhooks+"list", mlflowHandler(listRegistryWebhooks))
	server.Handle("PATCH", webhooks+"update", mlflowJSON(updateRegistryWebhook))
	server.Handle("DELETE", webhooks+"delete", mlflowHandler(deleteRegistryWebhook))
	server.Handle("POST", webhooks+"test", mlflowJSON(testRegistryWebhook))
}

type registryModel struct {
	ml.Model
	id          string
	lastVersion int
	versions    []*registryVersion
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

func createRegistryModel(req Request, request ml.CreateModelRequest) Response {
	s := req.Workspace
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
		id:    strconv.FormatInt(req.Workspace.nextID(), 10),
	}
	return Response{Body: ml.CreateModelResponse{RegisteredModel: &model}}
}

func updateRegistryModel(req Request, request ml.UpdateModelRequest) Response {
	model := req.Workspace.ModelRegistryModels[request.Name]
	if model == nil {
		return registryModelMissing(request.Name)
	}

	// MLflow rejects an update without a description, but an explicit empty string clears it.
	if request.Description == "" && !slices.Contains(request.ForceSendFields, "Description") {
		return apiError(400, "INVALID_PARAMETER_VALUE", "Description cannot be empty.")
	}

	model.Description = request.Description
	if request.Description == "" && !slices.Contains(model.ForceSendFields, "Description") {
		model.ForceSendFields = append(model.ForceSendFields, "Description")
	}
	return Response{Body: ml.UpdateModelResponse{RegisteredModel: model.snapshot()}}
}

func getRegistryModel(req Request) Response {
	name := req.URL.Query().Get("name")
	model := req.Workspace.ModelRegistryModels[name]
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
			// A cleared description reads back as "", as on the registry.
			ForceSendFields: model.ForceSendFields,
		},
	}}
}

func (m *registryModel) snapshot() *ml.Model {
	model := m.Model
	model.LatestVersions = m.latestVersions(nil)
	return &model
}

func renameRegistryModel(req Request, body ml.RenameModelRequest) Response {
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
	return Response{Body: ml.RenameModelResponse{RegisteredModel: model.snapshot()}}
}

func deleteRegistryModel(req Request) Response {
	s := req.Workspace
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

func listRegistryModels(req Request) Response {
	s := req.Workspace
	names := slices.Sorted(maps.Keys(s.ModelRegistryModels))
	if filter := req.URL.Query().Get("filter"); filter != "" {
		condition, value, ok := strings.Cut(strings.TrimSpace(filter), "'")
		if !ok || !strings.HasSuffix(value, "'") {
			return apiError(400, "INVALID_PARAMETER_VALUE", "Invalid model filter.")
		}
		value = strings.TrimSuffix(value, "'")
		switch strings.Join(strings.Fields(condition), " ") {
		case "name=", "name =":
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
	return Response{Body: ml.ListModelsResponse{
		RegisteredModels: page,
		NextPageToken:    token,
	}}
}

func setModelTag(req Request, body ml.SetModelTagRequest) Response {
	model := req.Workspace.ModelRegistryModels[body.Name]
	if model == nil {
		return registryModelMissing(body.Name)
	}
	tag := ml.ModelTag{Key: body.Key, Value: body.Value}
	model.Tags = mergeByKey(model.Tags, []ml.ModelTag{tag},
		func(t ml.ModelTag) string { return t.Key })
	return Response{}
}

func deleteRegistryModelTag(req Request) Response {
	q := req.URL.Query()
	model := req.Workspace.ModelRegistryModels[q.Get("name")]
	if model == nil {
		return registryModelMissing(q.Get("name"))
	}
	model.Tags = slices.DeleteFunc(model.Tags, func(t ml.ModelTag) bool {
		return t.Key == q.Get("key")
	})
	return Response{}
}
