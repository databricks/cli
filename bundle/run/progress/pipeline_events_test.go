package progress

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPipelineUpdateUrlEvent(t *testing.T) {
	event := NewPipelineUpdateUrlEvent("https://workspace.test", "update-id", "pipeline-id")

	assert.Equal(t, "Update URL: https://workspace.test/pipelines/pipeline-id/updates/update-id\n", event.String())

	encoded, err := json.Marshal(event)
	require.NoError(t, err)
	assert.JSONEq(t, `{
		"type": "pipeline_update_url",
		"update_id": "update-id",
		"pipeline_id": "pipeline-id",
		"url": "https://workspace.test/pipelines/pipeline-id/updates/update-id"
	}`, string(encoded))
}
