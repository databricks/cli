package libraries

import (
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/databricks-sdk-go/service/compute"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/stretchr/testify/assert"
)

func TestFindTasksWithLocalLibrariesEnvironmentDependencies(t *testing.T) {
	for _, tc := range []struct {
		dep      string
		expected int
	}{
		{
			dep:      "./dist/test.whl",
			expected: 1,
		},
		{
			dep:      " azure-communication-email==1.0.0b1",
			expected: 0,
		},
		{
			dep:      "com.databricks:spark-xml_2.12:0.17.0",
			expected: 0,
		},
	} {
		job := &resources.Job{}
		job.Tasks = []jobs.Task{{TaskKey: "main", EnvironmentKey: "env"}}
		job.Environments = []jobs.JobEnvironment{{
			EnvironmentKey: "env",
			Spec:           &compute.Environment{Dependencies: []string{"requests==2.32.0", tc.dep}},
		}}
		b := &bundle.Bundle{
			Config: config.Root{
				Resources: config.Resources{
					Jobs: map[string]*resources.Job{"job": job},
				},
			},
		}

		assert.Len(t, FindTasksWithLocalLibraries(b), tc.expected, tc.dep)
	}
}
