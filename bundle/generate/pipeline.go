package generate

import (
	"strings"

	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/yamlsaver"
	"github.com/databricks/databricks-sdk-go/service/pipelines"
)

var pipelineOrder = yamlsaver.NewOrder([]string{"name", "clusters", "configuration", "libraries"})

func ConvertPipelineToValue(pipeline *pipelines.PipelineSpec, rootPath, remoteRootPath string) (dyn.Value, error) {
	if pipeline.RootPath != "" {
		pipeline.RootPath = rootPath
	}

	if pipeline.Libraries != nil && remoteRootPath != "" {
		for i := range pipeline.Libraries {
			lib := &pipeline.Libraries[i]
			if lib.Glob != nil {
				lib.Glob.Include = strings.ReplaceAll(lib.Glob.Include, remoteRootPath, rootPath)
			}
		}
	}

	value := make(map[string]dyn.Value)
	return yamlsaver.ConvertToMapValue(pipeline, pipelineOrder, []string{"id", "deployment"}, value)
}
