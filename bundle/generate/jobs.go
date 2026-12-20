package generate

import (
	"github.com/databricks/cli/libs/yamlutil"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"go.yaml.in/yaml/v4"
)

var (
	jobOrder  = []string{"name", "job_clusters", "compute", "tasks"}
	taskOrder = []string{"task_key", "depends_on", "existing_cluster_id", "new_cluster", "job_cluster_key"}
)

func ConvertJobToValue(job *jobs.Job) (*yaml.Node, error) {
	value := yamlutil.Mapping()
	if job.Settings.Tasks != nil {
		tasks := yamlutil.Sequence()
		for _, task := range job.Settings.Tasks {
			v, err := convertTaskToValue(task, taskOrder)
			if err != nil {
				return nil, err
			}
			tasks.Content = append(tasks.Content, v)
		}
		yamlutil.Set(value, "tasks", tasks)
	}

	// We're processing job.Settings.Parameters separately to retain empty default values.
	if len(job.Settings.Parameters) > 0 {
		params := yamlutil.Sequence()
		for _, parameter := range job.Settings.Parameters {
			p := yamlutil.Mapping()
			yamlutil.Set(p, "name", yamlutil.String(parameter.Name))
			yamlutil.Set(p, "default", yamlutil.String(parameter.Default))
			params.Content = append(params.Content, p)
		}

		// Set before the conversion below, so parameters go right after the keys in jobOrder.
		yamlutil.Set(value, "parameters", params)
	}

	return yamlutil.FromStruct(job.Settings, jobOrder, []string{"format", "new_cluster", "existing_cluster_id", "deployment"}, value)
}

func convertTaskToValue(task jobs.Task, order []string) (*yaml.Node, error) {
	return yamlutil.FromStruct(task, order, []string{"format"}, yamlutil.Mapping())
}
