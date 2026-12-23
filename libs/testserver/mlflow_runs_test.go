package testserver

import (
	"testing"

	"github.com/databricks/databricks-sdk-go/service/ml"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMLflowMetricTies(t *testing.T) {
	run := mlflowRun{Run: ml.Run{Data: &ml.RunData{}}}
	for _, value := range []float64{0.3, 0.8, 0.5} {
		run.recordMetric(ml.Metric{Key: "score", Value: value, Timestamp: 10})
	}
	require.Len(t, run.Data.Metrics, 1)
	assert.Equal(t, 0.8, run.Data.Metrics[0].Value)
	assert.Len(t, run.history, 3)
}

func TestMLflowRunOutputs(t *testing.T) {
	s := NewFakeWorkspace("https://workspace.test", "test")
	s.mlflowRuns["training"] = &mlflowRun{}
	s.loggedModels["classifier"] = &ml.LoggedModel{}
	req := Request{Workspace: s}
	for _, step := range []int64{1, 2} {
		resp := logOutputs(req, ml.LogOutputsRequest{
			RunId:  "training",
			Models: []ml.ModelOutput{{ModelId: "classifier", Step: step}},
		})
		require.Equal(t, Response{}, resp)
	}
	assert.Equal(t, []ml.ModelOutput{
		{ModelId: "classifier", Step: 1},
		{ModelId: "classifier", Step: 2},
	}, s.mlflowRuns["training"].outputs)
}
