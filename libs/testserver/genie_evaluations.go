package testserver

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"

	"github.com/databricks/databricks-sdk-go/service/dashboards"
	"github.com/databricks/databricks-sdk-go/service/sql"
)

type genieEvalRun struct {
	dashboards.GenieEvalRunResponse
	results []dashboards.GenieEvalResult
	details map[string]dashboards.GenieEvalResultDetails
}

func (s *Server) genieCreateEvalRun(r genieRequest) any {
	var body dashboards.GenieCreateEvalRunRequest
	if err := json.Unmarshal(r.Body, &body); err != nil {
		return genieInvalid(err.Error())
	}
	config, err := r.space.config()
	if err != nil {
		return genieInvalid(err.Error())
	}
	run := &genieEvalRun{
		EvalRunId:        r.Workspace.nextDashboardID(),
		CreatedTimestamp: r.nowMilli(),
		RunByUser:        r.userID,
		EvalRunStatus:    dashboards.EvaluationStatusTypeDone,
		details:          make(map[string]dashboards.GenieEvalResultDetails),
	}
	ids := body.BenchmarkQuestionIds
	for _, q := range config.Benchmarks.Questions {
		if len(ids) > 0 && !slices.Contains(ids, q.ID) {
			continue
		}
		if len(q.Answer) == 0 {
			return genieInvalid("Benchmark requires a SQL answer")
		}
		run.results = append(run.results, dashboards.GenieEvalResult{
			SpaceId:             r.space.SpaceId,
			CreatedByUser:       r.userID,
			ResultId:            r.Workspace.nextDashboardID(),
			BenchmarkQuestionId: q.ID,
			Question:            strings.Join(q.Question, ""),
			BenchmarkAnswer:     strings.Join(q.Answer[0].Content, ""),
		})
	}
	if len(ids) > 0 && len(run.results) != len(ids) {
		return genieInvalid("Unknown or repeated benchmark question ID")
	}
	if len(run.results) == 0 {
		return genieInvalid("Space has no benchmark questions")
	}

	// Capture both responses at creation so later space edits cannot change a run.
	run.NumQuestions = int64(len(run.results))
	for i := range run.results {
		result := &run.results[i]
		details := s.evaluateGenieQuestion(r.space, *result, config.query(result.Question))
		result.Status = details.EvalRunStatus
		run.details[result.ResultId] = details
		if result.Status == dashboards.EvaluationStatusTypeDone ||
			result.Status == dashboards.EvaluationStatusTypeEvaluationFailed {
			run.NumDone++
		}
		if details.Assessment == dashboards.GenieEvalAssessmentGood {
			run.NumCorrect++
		}
	}
	run.LastUpdatedTimestamp = r.nowMilli()
	r.space.runs[run.EvalRunId] = run
	return run.GenieEvalRunResponse
}

func (s *Server) evaluateGenieQuestion(
	space *fakeGenieSpace, result dashboards.GenieEvalResult, query string,
) dashboards.GenieEvalResultDetails {
	actual := s.sqlSubmit(sql.ExecuteStatementRequest{Statement: query}, space.WarehouseId)
	expected := s.sqlSubmit(sql.ExecuteStatementRequest{
		Statement: result.BenchmarkAnswer,
	}, space.WarehouseId)
	details := dashboards.GenieEvalResultDetails{
		BenchmarkQuestionId: result.BenchmarkQuestionId,
		ResultId:            result.ResultId,
		SpaceId:             result.SpaceId,
		ActualResponse: []dashboards.GenieEvalResponse{{
			ResponseType:       dashboards.GenieEvalResponseTypeSql,
			Response:           query,
			SqlExecutionResult: actual,
		}},
		ExpectedResponse: []dashboards.GenieEvalResponse{{
			ResponseType:       dashboards.GenieEvalResponseTypeSql,
			Response:           result.BenchmarkAnswer,
			SqlExecutionResult: expected,
		}},
	}
	if actual.Status.State != sql.StatementStateSucceeded ||
		expected.Status.State != sql.StatementStateSucceeded {
		details.EvalRunStatus = dashboards.EvaluationStatusTypeEvaluationFailed
		return details
	}
	details.EvalRunStatus = dashboards.EvaluationStatusTypeDone
	details.Assessment = dashboards.GenieEvalAssessmentBad
	// The fake scores exact row matches in order, including every result chunk.
	if reflect.DeepEqual(s.genieRows(actual), s.genieRows(expected)) {
		details.Assessment = dashboards.GenieEvalAssessmentGood
	}
	return details
}

func genieGetEvalRun(r genieRequest) any {
	return r.run.GenieEvalRunResponse
}

func genieListEvalRuns(r genieRequest) any {
	var runs []dashboards.GenieEvalRunResponse
	for _, run := range listChildren(r.space.runs, "") {
		runs = append(runs, run.GenieEvalRunResponse)
	}
	slices.Reverse(runs)
	return geniePage(r.Request, "eval_runs", runs)
}

func genieListEvalResults(r genieRequest) any {
	return geniePage(r.Request, "eval_results", r.run.results)
}

func genieGetEvalResult(r genieRequest) any {
	details, ok := r.run.details[r.Vars["result_id"]]
	if !ok {
		return genieNotFound("evaluation result")
	}
	return details
}
