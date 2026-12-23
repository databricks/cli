package testserver

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"github.com/databricks/databricks-sdk-go/service/ml"
)

func addLoggedModelHandlers(server *Server) {
	const base = mlflowPath + "logged-models"
	const model = base + "/{model}"
	server.Handle("POST", base, mlflowJSON(createLoggedModel))
	server.Handle("POST", base+"/search", mlflowJSON(searchLoggedModels))
	server.Handle("GET", model, mlflowHandler(getLoggedModel))
	server.Handle("DELETE", model, mlflowHandler(deleteLoggedModel))
	server.Handle("PATCH", model, mlflowJSON(finalizeLoggedModel))
	server.Handle("POST", model+"/params", mlflowJSON(logModelParams))
	server.Handle("PATCH", model+"/tags", mlflowJSON(setModelTags))
	server.Handle("DELETE", model+"/tags/{key}", mlflowHandler(deleteModelTag))
}

func createLoggedModel(req Request, body ml.CreateLoggedModelRequest) Response {
	s := req.Workspace
	exp := s.Experiments[body.ExperimentId].Experiment
	if exp == nil || exp.LifecycleStage != "active" {
		return mlflowNotFound("Active experiment", body.ExperimentId)
	}
	if body.SourceRunId != "" {
		run := s.mlflowRuns[body.SourceRunId]
		if run == nil || run.Info.ExperimentId != exp.ExperimentId {
			return mlflowNotFound("Source run", body.SourceRunId)
		}
	}
	id := "m-" + nextDashboardID()
	now := req.nowMilli()
	creator, _ := strconv.ParseInt(s.CurrentUser().Id, 10, 64)
	root := strings.TrimSuffix(exp.ArtifactLocation, "/")
	model := &ml.LoggedModel{
		Info: &ml.LoggedModelInfo{
			ModelId:                id,
			Name:                   body.Name,
			ExperimentId:           exp.ExperimentId,
			ModelType:              body.ModelType,
			SourceRunId:            body.SourceRunId,
			Tags:                   body.Tags,
			Status:                 ml.LoggedModelStatusLoggedModelPending,
			ArtifactUri:            root + "/models/" + id + "/artifacts",
			CreationTimestampMs:    now,
			LastUpdatedTimestampMs: now,
			CreatorId:              creator,
		},
		Data: &ml.LoggedModelData{Params: body.Params},
	}
	s.loggedModels[id] = model
	return Response{Body: ml.CreateLoggedModelResponse{Model: model}}
}

func getLoggedModel(req Request) Response {
	id := req.Vars["model"]
	model := req.Workspace.loggedModels[id]
	if model == nil {
		return mlflowNotFound("Logged model", id)
	}
	return Response{Body: ml.GetLoggedModelResponse{Model: model}}
}

func searchLoggedModels(req Request, body ml.SearchLoggedModelsRequest) Response {
	if body.Filter != "" || len(body.Datasets) > 0 || len(body.OrderBy) > 0 {
		return apiError(400, "INVALID_PARAMETER_VALUE",
			"Model filters and custom ordering are unsupported by the test server.")
	}
	var models []ml.LoggedModel
	for _, model := range req.Workspace.loggedModels {
		if slices.Contains(body.ExperimentIds, model.Info.ExperimentId) {
			models = append(models, *model)
		}
	}
	slices.SortFunc(models, func(a, b ml.LoggedModel) int {
		return cmp.Compare(b.Info.CreationTimestampMs, a.Info.CreationTimestampMs)
	})
	size := min(cmp.Or(body.MaxResults, 50), 50)
	page, token, invalid := pageFromToken(models, size, body.PageToken)
	if invalid != nil {
		return *invalid
	}
	return Response{Body: ml.SearchLoggedModelsResponse{
		Models: page, NextPageToken: token,
	}}
}

func finalizeLoggedModel(req Request, body ml.FinalizeLoggedModelRequest) Response {
	id := req.Vars["model"]
	model := req.Workspace.loggedModels[id]
	if model == nil {
		return mlflowNotFound("Logged model", id)
	}
	if body.Status != ml.LoggedModelStatusLoggedModelReady &&
		body.Status != ml.LoggedModelStatusLoggedModelUploadFailed {
		return apiError(400, "INVALID_PARAMETER_VALUE", "Expected a final model status.")
	}
	model.Info.Status = body.Status
	model.Info.LastUpdatedTimestampMs = req.nowMilli()
	return Response{Body: ml.FinalizeLoggedModelResponse{Model: model}}
}

func deleteLoggedModel(req Request) Response {
	id := req.Vars["model"]
	if req.Workspace.loggedModels[id] == nil {
		return mlflowNotFound("Logged model", id)
	}
	delete(req.Workspace.loggedModels, id)
	return Response{}
}

func logModelParams(req Request, body ml.LogLoggedModelParamsRequest) Response {
	id := req.Vars["model"]
	model := req.Workspace.loggedModels[id]
	if model == nil {
		return mlflowNotFound("Logged model", id)
	}
	return addMLflowParams(&model.Data.Params, body.Params)
}

func setModelTags(req Request, body ml.SetLoggedModelTagsRequest) Response {
	id := req.Vars["model"]
	model := req.Workspace.loggedModels[id]
	if model == nil {
		return mlflowNotFound("Logged model", id)
	}
	for _, tag := range body.Tags {
		model.Info.Tags = setMLflowTag(model.Info.Tags, tag)
	}
	model.Info.LastUpdatedTimestampMs = req.nowMilli()
	return Response{}
}

func deleteModelTag(req Request) Response {
	id := req.Vars["model"]
	model := req.Workspace.loggedModels[id]
	if model == nil {
		return mlflowNotFound("Logged model", id)
	}
	return deleteMLflowTag(&model.Info.Tags, req.Vars["key"])
}
