package testserver

import (
	"cmp"
	"encoding/json"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/databricks/databricks-sdk-go/service/ml"
)

// Run exposes only the latest metrics. Bulk operations use server timestamps,
// independent of the caller's start_time and end_time.
type mlflowRun struct {
	ml.Run
	// The classic SDK omits the outputs field of MLflow's Run message.
	Outputs struct {
		ModelOutputs []ml.ModelOutput `json:"model_outputs"`
	} `json:"outputs,omitzero"`
	history   []ml.Metric
	createdAt int64
	deletedAt int64
}

func addMLflowRunHandlers(server *Server) {
	const base = mlflowPath + "runs/"
	server.Handle("POST", base+"create", mlflowJSON(createMLflowRun))
	server.Handle("GET", base+"get", mlflowHandler(getMLflowRun))
	server.Handle("POST", base+"search", mlflowJSON(searchMLflowRuns))
	server.Handle("POST", base+"update", mlflowJSON(updateMLflowRun))
	server.Handle("POST", base+"delete", mlflowJSON(deleteMLflowRun))
	server.Handle("POST", base+"restore", mlflowJSON(restoreMLflowRun))
	const bulk = mlflowPath + "databricks/runs/"
	server.Handle("POST", bulk+"delete-runs", mlflowJSON(deleteMLflowRuns))
	server.Handle("POST", bulk+"restore-runs", mlflowJSON(restoreMLflowRuns))
	server.Handle("POST", base+"log-batch", mlflowJSON(logBatch))
	server.Handle("POST", base+"log-metric", mlflowJSON(logMetric))
	server.Handle("POST", base+"log-parameter", mlflowJSON(logParam))
	server.Handle("POST", base+"log-inputs", mlflowJSON(logInputs))
	server.Handle("POST", base+"log-model", mlflowJSON(logModel))
	server.Handle("POST", base+"outputs", mlflowJSON(logOutputs))
	server.Handle("POST", base+"set-tag", mlflowJSON(setRunTag))
	server.Handle("POST", base+"delete-tag", mlflowJSON(deleteRunTag))
	server.Handle("GET", mlflowPath+"metrics/get-history", mlflowHandler(metricHistory))
	server.Handle("GET", mlflowPath+"artifacts/list", mlflowHandler(listArtifacts))
}

func createMLflowRun(req Request, body ml.CreateRun) Response {
	s := req.Workspace
	exp := s.activeExperiment(body.ExperimentId)
	if exp == nil {
		return mlflowNotFound("Active experiment", body.ExperimentId)
	}
	id := nextDashboardID()
	now := req.nowMilli()
	info := &ml.RunInfo{
		RunId:          id,
		RunUuid:        id,
		RunName:        body.RunName,
		ExperimentId:   body.ExperimentId,
		ArtifactUri:    strings.TrimSuffix(exp.ArtifactLocation, "/") + "/" + id + "/artifacts",
		StartTime:      cmp.Or(body.StartTime, now),
		UserId:         cmp.Or(body.UserId, s.CurrentUser().UserName),
		Status:         ml.RunInfoStatusRunning,
		LifecycleStage: "active",
	}
	run := &mlflowRun{
		Info: info, Data: &ml.RunData{Tags: body.Tags},
		createdAt: now,
	}
	s.mlflowRuns[id] = run
	return Response{Body: ml.CreateRunResponse{Run: &run.Run}}
}

func queryRunID(req Request) string {
	q := req.URL.Query()
	return cmp.Or(q.Get("run_id"), q.Get("run_uuid"))
}

func getMLflowRun(req Request) Response {
	id := queryRunID(req)
	run := req.Workspace.mlflowRuns[id]
	if run == nil {
		return mlflowNotFound("Run", id)
	}
	return Response{Body: map[string]*mlflowRun{"run": run}}
}

func searchMLflowRuns(req Request, body ml.SearchRuns) Response {
	if body.Filter != "" || len(body.OrderBy) > 0 {
		return apiError(400, "INVALID_PARAMETER_VALUE",
			"Run filters and custom ordering are unsupported by the test server.")
	}
	var runs []ml.Run
	for _, run := range req.Workspace.mlflowRuns {
		if slices.Contains(body.ExperimentIds, run.Info.ExperimentId) &&
			matchesMLflowView(run.Info.LifecycleStage, body.RunViewType) {
			runs = append(runs, run.Run)
		}
	}
	slices.SortFunc(runs, func(a, b ml.Run) int {
		return cmp.Or(cmp.Compare(b.Info.StartTime, a.Info.StartTime),
			cmp.Compare(a.Info.RunId, b.Info.RunId))
	})
	page, token, invalid := pageFromToken(runs, cmp.Or(body.MaxResults, 1000),
		body.PageToken)
	if invalid != nil {
		return *invalid
	}
	return Response{Body: ml.SearchRunsResponse{Runs: page, NextPageToken: token}}
}

func updateMLflowRun(req Request, body ml.UpdateRun) Response {
	id := cmp.Or(body.RunId, body.RunUuid)
	run := req.Workspace.mlflowRuns[id]
	if run == nil {
		return mlflowNotFound("Run", id)
	}
	info := run.Info
	info.RunName = cmp.Or(body.RunName, info.RunName)
	info.Status = cmp.Or(ml.RunInfoStatus(body.Status), info.Status)
	info.EndTime = cmp.Or(body.EndTime, info.EndTime)
	return Response{Body: ml.UpdateRunResponse{RunInfo: info}}
}

func (r *mlflowRun) setStage(stage string) {
	r.Info.LifecycleStage = stage
	if stage == "deleted" {
		r.deletedAt = nowMilli()
	} else {
		r.deletedAt = 0
	}
}

func deleteMLflowRun(req Request, body ml.DeleteRun) Response {
	return req.Workspace.setRunStage(body.RunId, "deleted")
}

func restoreMLflowRun(req Request, body ml.RestoreRun) Response {
	return req.Workspace.setRunStage(body.RunId, "active")
}

func (s *FakeWorkspace) setRunStage(id, stage string) Response {
	run := s.mlflowRuns[id]
	if run == nil {
		return mlflowNotFound("Run", id)
	}
	run.setStage(stage)
	return Response{}
}

func deleteMLflowRuns(req Request, body ml.DeleteRuns) Response {
	return req.Workspace.changeRunStages(body.ExperimentId, body.MaxRuns,
		body.MaxTimestampMillis, "deleted")
}

func restoreMLflowRuns(req Request, body ml.RestoreRuns) Response {
	return req.Workspace.changeRunStages(body.ExperimentId, body.MaxRuns,
		body.MinTimestampMillis, "active")
}

func (s *FakeWorkspace) changeRunStages(
	expID string, limit int, cutoff int64, stage string,
) Response {
	if _, ok := s.Experiments[expID]; !ok {
		return mlflowNotFound("Experiment", expID)
	}
	if limit < 0 || limit > 10000 {
		return apiError(400, "INVALID_PARAMETER_VALUE", "Invalid max_runs.")
	}
	limit = cmp.Or(limit, 10000)
	count := 0
	for _, id := range slices.Sorted(maps.Keys(s.mlflowRuns)) {
		run := s.mlflowRuns[id]
		if run.Info.ExperimentId != expID || run.Info.LifecycleStage == stage {
			continue
		}
		if stage == "deleted" && run.createdAt > cutoff ||
			stage == "active" && run.deletedAt < cutoff {
			continue
		}
		run.setStage(stage)
		count++
		if count == limit {
			break
		}
	}
	// Both bulk APIs return an explicit zero when no runs match. The SDK
	// would omit that count without ForceSendFields.
	if stage == "deleted" {
		return Response{Body: ml.DeleteRunsResponse{
			RunsDeleted: count, ForceSendFields: []string{"RunsDeleted"},
		}}
	}
	return Response{Body: ml.RestoreRunsResponse{
		RunsRestored: count, ForceSendFields: []string{"RunsRestored"},
	}}
}

func listArtifacts(req Request) Response {
	id := queryRunID(req)
	run := req.Workspace.mlflowRuns[id]
	if run == nil {
		return mlflowNotFound("Run", id)
	}
	root := dbfsCleanPath(run.Info.ArtifactUri)
	dir := path.Join(root, req.URL.Query().Get("path"))
	if dir != root && !strings.HasPrefix(dir, root+"/") {
		return apiError(400, "INVALID_PARAMETER_VALUE", "Invalid artifact path.")
	}
	resp := ml.ListArtifactsResponse{RootUri: run.Info.ArtifactUri}
	for _, entry := range req.Workspace.dbfsState().children(dir) {
		resp.Files = append(resp.Files, ml.FileInfo{
			Path:  strings.TrimPrefix(entry.Path, root+"/"),
			IsDir: entry.IsDir, FileSize: entry.FileSize,
		})
	}
	return Response{Body: resp}
}

func metricHistory(req Request) Response {
	id := queryRunID(req)
	run := req.Workspace.mlflowRuns[id]
	if run == nil {
		return mlflowNotFound("Run", id)
	}
	key := req.URL.Query().Get("metric_key")
	var metrics []ml.Metric
	for _, m := range run.history {
		if m.Key == key {
			metrics = append(metrics, m)
		}
	}
	page, token, invalid := pageByOffset(req, metrics, "max_results")
	if invalid != nil {
		return *invalid
	}
	return Response{Body: ml.GetMetricHistoryResponse{
		Metrics: page, NextPageToken: token,
	}}
}

func (r *mlflowRun) recordMetric(m ml.Metric) {
	r.history = append(r.history, m)
	for i, old := range r.Data.Metrics {
		if m.Key == old.Key {
			// Databricks keeps the first value for a given step and timestamp.
			if m.Step > old.Step ||
				m.Step == old.Step && m.Timestamp > old.Timestamp {
				r.Data.Metrics[i] = m
			}
			return
		}
	}
	r.Data.Metrics = append(r.Data.Metrics, m)
}

func logMetric(req Request, body ml.LogMetric) Response {
	m := ml.Metric{
		Key: body.Key, Value: body.Value, Timestamp: body.Timestamp, Step: body.Step,
		DatasetName: body.DatasetName, DatasetDigest: body.DatasetDigest,
		ModelId: body.ModelId,
	}
	return logBatch(req, ml.LogBatch{
		RunId: cmp.Or(body.RunId, body.RunUuid), Metrics: []ml.Metric{m},
	})
}

func logParam(req Request, body ml.LogParam) Response {
	return logBatch(req, ml.LogBatch{
		RunId:  cmp.Or(body.RunId, body.RunUuid),
		Params: []ml.Param{{Key: body.Key, Value: body.Value}},
	})
}

func setRunTag(req Request, body ml.SetTag) Response {
	return logBatch(req, ml.LogBatch{
		RunId: cmp.Or(body.RunId, body.RunUuid),
		Tags:  []ml.RunTag{{Key: body.Key, Value: body.Value}},
	})
}

func logBatch(req Request, body ml.LogBatch) Response {
	run := req.Workspace.mlflowRuns[body.RunId]
	if run == nil {
		return mlflowNotFound("Run", body.RunId)
	}
	for _, m := range body.Metrics {
		m.RunId = body.RunId
		if m.ModelId != "" {
			model := req.Workspace.loggedModels[m.ModelId]
			if model == nil {
				return mlflowNotFound("Logged model", m.ModelId)
			}
			model.Data.Metrics = append(model.Data.Metrics, m)
		}
		run.recordMetric(m)
	}
	for _, tag := range body.Tags {
		run.Data.Tags = setMLflowTag(run.Data.Tags, tag)
	}
	return addMLflowParams(&run.Data.Params, body.Params)
}

func deleteRunTag(req Request, body ml.DeleteTag) Response {
	run := req.Workspace.mlflowRuns[body.RunId]
	if run == nil {
		return mlflowNotFound("Run", body.RunId)
	}
	return deleteMLflowTag(&run.Data.Tags, body.Key)
}

func logInputs(req Request, body ml.LogInputs) Response {
	run := req.Workspace.mlflowRuns[body.RunId]
	if run == nil {
		return mlflowNotFound("Run", body.RunId)
	}
	for _, input := range body.Models {
		if req.Workspace.loggedModels[input.ModelId] == nil {
			return mlflowNotFound("Logged model", input.ModelId)
		}
	}
	if run.Inputs == nil {
		run.Inputs = &ml.RunInputs{}
	}
	run.Inputs.DatasetInputs = append(run.Inputs.DatasetInputs, body.Datasets...)
	run.Inputs.ModelInputs = append(run.Inputs.ModelInputs, body.Models...)
	return Response{}
}

func logOutputs(req Request, body ml.LogOutputsRequest) Response {
	run := req.Workspace.mlflowRuns[body.RunId]
	if run == nil {
		return mlflowNotFound("Run", body.RunId)
	}
	for _, output := range body.Models {
		if req.Workspace.loggedModels[output.ModelId] == nil {
			return mlflowNotFound("Logged model", output.ModelId)
		}
	}
	run.Outputs.ModelOutputs = append(run.Outputs.ModelOutputs, body.Models...)
	return Response{}
}

// The older log-model endpoint appends MLmodel metadata to a run tag.
func logModel(req Request, body ml.LogModel) Response {
	run := req.Workspace.mlflowRuns[body.RunId]
	if run == nil {
		return mlflowNotFound("Run", body.RunId)
	}
	const key = "mlflow.log-model.history"
	var history []json.RawMessage
	for _, tag := range run.Data.Tags {
		if tag.Key == key {
			if err := json.Unmarshal([]byte(tag.Value), &history); err != nil {
				return apiError(400, "INVALID_PARAMETER_VALUE", err.Error())
			}
		}
	}
	history = append(history, json.RawMessage(body.ModelJson))
	value, err := json.Marshal(history)
	if err != nil {
		return apiError(400, "INVALID_PARAMETER_VALUE", err.Error())
	}
	run.Data.Tags = setMLflowTag(run.Data.Tags, ml.RunTag{Key: key, Value: string(value)})
	return Response{}
}
