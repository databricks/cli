package testserver

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/databricks/databricks-sdk-go/service/ml"
)

func (s *FakeWorkspace) ExperimentCreate(req Request) Response {
	defer s.LockUnlock()()

	var experiment ml.CreateExperiment
	if err := json.Unmarshal(req.Body, &experiment); err != nil {
		return Response{
			Body:       fmt.Sprintf("request parsing error: %s", err),
			StatusCode: http.StatusBadRequest,
		}
	}

	testUser := s.CurrentUser()

	// Server appends these tags automatically to experiments.
	// We replicate that behavior in the test server as well.
	appendTags := []ml.ExperimentTag{
		{
			Key:   "mlflow.ownerId",
			Value: testUser.Id,
		},
		{
			Key:   "mlflow.experiment.sourceName",
			Value: experiment.Name,
		},
		{
			Key:   "mlflow.ownerId",
			Value: testUser.Id,
		},
		{
			Key:   "mlflow.ownerEmail",
			Value: testUser.UserName,
		},
		{
			Key:   "mlflow.experimentType",
			Value: "MLFLOW_EXPERIMENT",
		},
	}

	experimentId := strconv.FormatInt(s.nextID(), 10)

	if experiment.ArtifactLocation == "" {
		experiment.ArtifactLocation = "dbfs:/databricks/mlflow-tracking/" + experimentId
	}

	// Strip /Workspace prefix from experiment name to match cloud behavior
	// Input: //Workspace/Users/foo -> Output: /Users/foo
	experimentName := experiment.Name
	// Remove double slash used for Windows compatibility
	if strings.HasPrefix(experimentName, "//") {
		experimentName = strings.TrimPrefix(experimentName, "/")
	}
	// Remove /Workspace prefix
	experimentName = strings.TrimPrefix(experimentName, "/Workspace")

	if existing := s.experimentByName(experimentName); existing != nil &&
		existing.LifecycleStage == "active" {
		return apiError(409, "RESOURCE_ALREADY_EXISTS", "Experiment already exists.")
	}

	// Create the experiment
	exp := ml.Experiment{
		ExperimentId:     experimentId,
		Name:             experimentName,
		ArtifactLocation: experiment.ArtifactLocation,
		Tags:             append(experiment.Tags, appendTags...),
		LifecycleStage:   "active",
		// Echo back like the real GetExperiment; omitting this immutable field triggers a spurious recreate.
		TraceLocation: experiment.TraceLocation,
	}

	s.Experiments[experimentId] = ml.GetExperimentResponse{
		Experiment: &exp,
	}

	return Response{
		Body: ml.CreateExperimentResponse{
			ExperimentId: experimentId,
		},
	}
}

func (s *FakeWorkspace) ExperimentUpdate(req Request) Response {
	defer s.LockUnlock()()

	var updateReq ml.UpdateExperiment
	if err := json.Unmarshal(req.Body, &updateReq); err != nil {
		return Response{
			Body:       fmt.Sprintf("request parsing error: %s", err),
			StatusCode: http.StatusBadRequest,
		}
	}

	experiment := s.activeExperiment(updateReq.ExperimentId)
	if experiment == nil {
		return Response{
			StatusCode: http.StatusNotFound,
			Body:       map[string]string{"message": fmt.Sprintf("Experiment %s not found", updateReq.ExperimentId)},
		}
	}

	// Update the experiment
	if updateReq.NewName != "" {
		if existing := s.experimentByName(updateReq.NewName); existing != nil &&
			existing != experiment && existing.LifecycleStage == "active" {
			return apiError(409, "RESOURCE_ALREADY_EXISTS", "Experiment already exists.")
		}
		experiment.Name = updateReq.NewName

		// The server modifies the value of the tag as well. Mimic that behavior
		// in the test server as well.
		for i := range experiment.Tags {
			if experiment.Tags[i].Key == "mlflow.experiment.sourceName" {
				experiment.Tags[i].Value = updateReq.NewName
			}
		}
	}

	return Response{}
}

const mlflowPath = "/api/2.0/mlflow/"

// Encode while locked because responses share pointers and slices with later writes.
func mlflowHandler(handle func(Request) Response) HandlerFunc {
	return func(req Request) any {
		defer req.Workspace.LockUnlock()()
		resp := handle(req)
		if resp.Body != nil {
			data, err := json.Marshal(resp.Body)
			if err != nil {
				return apiError(500, "INTERNAL_ERROR", err.Error())
			}
			resp.Body = data
			resp.Headers = getJsonHeaders()
		}
		return resp
	}
}

func mlflowJSON[T any](handle func(Request, T) Response) HandlerFunc {
	return mlflowHandler(func(req Request) Response {
		var body T
		if err := json.Unmarshal(req.Body, &body); err != nil {
			return apiError(400, "INVALID_PARAMETER_VALUE", err.Error())
		}
		return handle(req, body)
	})
}

func mlflowNotFound(kind, id string) Response {
	return apiError(404, "RESOURCE_DOES_NOT_EXIST", kind+" "+id+" not found.")
}

func addExperimentHandlers(server *Server) {
	const base = mlflowPath + "experiments/"
	server.Handle("POST", base+"create", func(req Request) any {
		return req.Workspace.ExperimentCreate(req)
	})
	server.Handle("POST", base+"update", func(req Request) any {
		return req.Workspace.ExperimentUpdate(req)
	})
	server.Handle("GET", base+"get", mlflowHandler(func(req Request) Response {
		id := req.URL.Query().Get("experiment_id")
		if id == "" {
			return apiError(400, "INVALID_PARAMETER_VALUE", "experiment_id is required")
		}
		// The service returns deleted experiments. The fake deliberately returns
		// 404 to preserve the deletion contract in bundle/direct/dresources.TestAll.
		exp := req.Workspace.activeExperiment(id)
		if exp == nil {
			return mlflowNotFound("Experiment", id)
		}
		return Response{Body: ml.GetExperimentResponse{Experiment: exp}}
	}))
	server.Handle("GET", base+"get-by-name", mlflowHandler(func(req Request) Response {
		name := req.URL.Query().Get("experiment_name")
		exp := req.Workspace.experimentByName(name)
		if exp == nil {
			return mlflowNotFound("Experiment", name)
		}
		return Response{Body: ml.GetExperimentByNameResponse{Experiment: exp}}
	}))
	server.Handle("POST", base+"delete", mlflowJSON(deleteExperiment))
	server.Handle("POST", base+"restore", mlflowJSON(restoreExperiment))
	server.Handle("POST", base+"set-experiment-tag", mlflowJSON(setExperimentTag))
	server.Handle("GET", base+"list", mlflowHandler(listExperiments))
	server.Handle("POST", base+"search", mlflowJSON(searchExperiments))
}

func (s *FakeWorkspace) activeExperiment(id string) *ml.Experiment {
	exp := s.Experiments[id].Experiment
	if exp == nil || exp.LifecycleStage != "active" {
		return nil
	}
	return exp
}

func (s *FakeWorkspace) experimentByName(name string) *ml.Experiment {
	var deleted *ml.Experiment
	for _, entry := range s.Experiments {
		exp := entry.Experiment
		if exp.Name == name {
			if exp.LifecycleStage == "active" {
				return exp
			}
			if deleted == nil || exp.ExperimentId > deleted.ExperimentId {
				deleted = exp
			}
		}
	}
	return deleted
}

func deleteExperiment(req Request, body ml.DeleteExperiment) Response {
	return req.Workspace.setExperimentStage(body.ExperimentId, "deleted")
}

func restoreExperiment(req Request, body ml.RestoreExperiment) Response {
	return req.Workspace.setExperimentStage(body.ExperimentId, "active")
}

func (s *FakeWorkspace) setExperimentStage(id, stage string) Response {
	exp := s.Experiments[id].Experiment
	if exp == nil {
		return mlflowNotFound("Experiment", id)
	}
	if exp.LifecycleStage == stage {
		return Response{}
	}
	if stage == "active" && s.experimentByName(exp.Name).LifecycleStage == "active" {
		return apiError(409, "RESOURCE_ALREADY_EXISTS", "Experiment already exists.")
	}
	exp.LifecycleStage = stage
	// One time for all runs: taking it per run would hand times out in map order.
	now := s.nowMilli()
	for _, run := range s.mlflowRuns {
		if run.Info.ExperimentId == id {
			run.setStage(stage, now)
		}
	}
	return Response{}
}

func setExperimentTag(req Request, tag ml.SetExperimentTag) Response {
	exp := req.Workspace.activeExperiment(tag.ExperimentId)
	if exp == nil {
		return mlflowNotFound("Experiment", tag.ExperimentId)
	}
	exp.Tags = setMLflowTag(exp.Tags, ml.ExperimentTag{Key: tag.Key, Value: tag.Value})
	return Response{}
}

type mlflowTag interface {
	ml.RunTag | ml.ExperimentTag | ml.LoggedModelTag
}

func setMLflowTag[T mlflowTag](tags []T, tag T) []T {
	for i, old := range tags {
		if ml.RunTag(old).Key == ml.RunTag(tag).Key {
			tags[i] = tag
			return tags
		}
	}
	return append(tags, tag)
}

func deleteMLflowTag[T mlflowTag](tags *[]T, key string) Response {
	for i, old := range *tags {
		if ml.RunTag(old).Key == key {
			*tags = slices.Delete(*tags, i, i+1)
			return Response{}
		}
	}
	return mlflowNotFound("Tag", key)
}

// Repeating a parameter is idempotent only when the value is unchanged.
func addMLflowParams[T ml.Param | ml.LoggedModelParameter](
	params *[]T, values []T,
) Response {
	for _, value := range values {
		param := ml.Param(value)
		i := slices.IndexFunc(*params, func(old T) bool {
			return ml.Param(old).Key == param.Key
		})
		if i < 0 {
			*params = append(*params, value)
		} else if ml.Param((*params)[i]).Value != param.Value {
			return apiError(400, "INVALID_PARAMETER_VALUE",
				"Cannot change the value of parameter "+param.Key+".")
		}
	}
	return Response{}
}

func matchesMLflowView(stage string, view ml.ViewType) bool {
	switch view {
	case ml.ViewTypeAll:
		return true
	case ml.ViewTypeDeletedOnly:
		return stage == "deleted"
	default:
		return stage == "active"
	}
}

func listExperiments(req Request) Response {
	q := req.URL.Query()
	size, _ := strconv.Atoi(q.Get("max_results"))
	return searchExperiments(req, ml.SearchExperiments{
		ViewType:   ml.ViewType(q.Get("view_type")),
		MaxResults: int64(size),
		PageToken:  q.Get("page_token"),
	})
}

func searchExperiments(req Request, body ml.SearchExperiments) Response {
	if len(body.OrderBy) > 0 {
		return apiError(400, "INVALID_PARAMETER_VALUE",
			"Custom experiment ordering is unsupported by the test server.")
	}
	match := func(string) bool { return true }
	if body.Filter != "" {
		var ok bool
		if match, ok = experimentNameFilter(body.Filter); !ok {
			return apiError(400, "INVALID_PARAMETER_VALUE",
				"Only name equality and name LIKE are supported by the test server.")
		}
	}
	var items []ml.Experiment
	for _, entry := range req.Workspace.Experiments {
		exp := entry.Experiment
		if matchesMLflowView(exp.LifecycleStage, body.ViewType) && match(exp.Name) {
			items = append(items, *exp)
		}
	}
	// The fake assigns increasing IDs in creation order.
	slices.SortFunc(items, func(a, b ml.Experiment) int {
		return cmp.Compare(b.ExperimentId, a.ExperimentId)
	})
	size := cmp.Or(int(body.MaxResults), 1000)
	page, token, invalid := pageFromToken(items, size, body.PageToken)
	if invalid != nil {
		return *invalid
	}
	return Response{Body: ml.SearchExperimentsResponse{
		Experiments: page, NextPageToken: token,
	}}
}

// experimentNameFilter parses a search filter on the name, name = 'x' or name LIKE 'x%' with the
// SQL wildcards % and _, into a match.
func experimentNameFilter(filter string) (func(string) bool, bool) {
	field, op, value := "", "", ""
	if f, v, ok := strings.Cut(filter, "="); ok {
		field, op, value = f, "=", v
	} else if f, v, ok := strings.Cut(filter, " LIKE "); ok {
		field, op, value = f, "LIKE", v
	}
	value = strings.TrimSpace(value)
	if strings.TrimSpace(field) != "name" || len(value) < 2 || value[0] != '\'' || value[len(value)-1] != '\'' {
		return nil, false
	}
	value = strings.ReplaceAll(value[1:len(value)-1], "''", "'")
	if op == "=" {
		return func(name string) bool { return name == value }, true
	}
	var pattern strings.Builder
	pattern.WriteString("^")
	for _, r := range value {
		switch r {
		case '%':
			pattern.WriteString(".*")
		case '_':
			pattern.WriteString(".")
		default:
			pattern.WriteString(regexp.QuoteMeta(string(r)))
		}
	}
	pattern.WriteString("$")
	re := regexp.MustCompile(pattern.String())
	return re.MatchString, true
}
