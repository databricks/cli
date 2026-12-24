package testserver

import (
	"testing"

	"github.com/databricks/databricks-sdk-go/service/ml"
	"github.com/stretchr/testify/assert"
)

func TestMLflowMetricTies(t *testing.T) {
	run := mlflowRun{Data: &ml.RunData{}}
	first := ml.Metric{Key: "loss", Step: 1, Timestamp: 2000, Value: 0.5}
	higherStep := ml.Metric{Key: "loss", Step: 2, Timestamp: 1000, Value: 0.9}
	run.recordMetric(first)
	run.recordMetric(higherStep)
	assert.Equal(t, []ml.Metric{higherStep}, run.Data.Metrics)

	run.recordMetric(first)
	assert.Equal(t, []ml.Metric{higherStep}, run.Data.Metrics)

	later := ml.Metric{Key: "loss", Step: 2, Timestamp: 2000, Value: 0.3}
	tied := ml.Metric{Key: "loss", Step: 2, Timestamp: 2000, Value: 0.8}
	run.recordMetric(later)
	run.recordMetric(tied)
	assert.Equal(t, []ml.Metric{later}, run.Data.Metrics)
	assert.Equal(t, []ml.Metric{first, higherStep, first, later, tied}, run.history)
}
