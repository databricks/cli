package testserver

import (
	"testing"

	"github.com/databricks/databricks-sdk-go/service/ml"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMLflowMetricTies(t *testing.T) {
	run := mlflowRun{Data: &ml.RunData{}}
	for _, value := range []float64{0.3, 0.8, 0.5} {
		run.recordMetric(ml.Metric{Key: "score", Value: value, Timestamp: 10})
	}
	require.Len(t, run.Data.Metrics, 1)
	assert.InDelta(t, 0.8, run.Data.Metrics[0].Value, 1e-9)
	assert.Len(t, run.history, 3)
}
