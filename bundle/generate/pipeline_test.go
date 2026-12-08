package generate_test

import (
	"testing"

	"github.com/databricks/cli/bundle/generate"
	"github.com/databricks/databricks-sdk-go/service/pipelines"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConvertPipelineToValueOmitsDeployment(t *testing.T) {
	pipeline := &pipelines.PipelineSpec{
		Name: "generated-pipeline",
		Deployment: &pipelines.PipelineDeployment{
			Kind:             "BUNDLE",
			DeploymentId:     "123",
			VersionId:        "4",
			MetadataFilePath: "/Workspace/state/metadata.json",
		},
	}

	value, err := generate.ConvertPipelineToValue(pipeline, "", "")
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"name": "generated-pipeline"}, value.AsAny())
}

func TestConvertPipelinePreservesWritableSettings(test *testing.T) {
	pipeline := &pipelines.PipelineSpec{
		Name:            "generated-pipeline",
		Storage:         "/Volumes/catalog/schema/volume/pipeline",
		Edition:         "ADVANCED",
		Development:     false,
		ForceSendFields: []string{"Development"},
	}
	value, err := generate.ConvertPipelineToValue(pipeline, "", "")
	require.NoError(test, err)
	assert.Equal(test, pipeline.Storage, value.Get("storage").MustString())
	assert.Equal(test, pipeline.Edition, value.Get("edition").MustString())
	assert.False(test, value.Get("development").MustBool())
}
