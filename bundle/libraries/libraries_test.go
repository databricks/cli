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

func TestFindTasksWithLocalLibrariesForEachTask(t *testing.T) {
	for _, tc := range []struct {
		name     string
		library  compute.Library
		expected int
	}{
		{
			name:     "local wheel",
			library:  compute.Library{Whl: "./dist/test.whl"},
			expected: 1,
		},
		{
			name:     "workspace wheel",
			library:  compute.Library{Whl: "/Workspace/Shared/test.whl"},
			expected: 0,
		},
		{
			name:     "local jar",
			library:  compute.Library{Jar: "./target/test.jar"},
			expected: 0,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			job := &resources.Job{}
			job.Tasks = []jobs.Task{{
				TaskKey: "loop",
				ForEachTask: &jobs.ForEachTask{
					Inputs: "[1, 2]",
					Task: jobs.Task{
						TaskKey:   "loop_iteration",
						Libraries: []compute.Library{tc.library},
					},
				},
			}}
			b := &bundle.Bundle{
				Config: config.Root{
					Resources: config.Resources{
						Jobs: map[string]*resources.Job{"job": job},
					},
				},
			}

			assert.Len(t, FindTasksWithLocalLibraries(b), tc.expected)
			assert.Empty(t, FindTasksWithLocalLibrariesByJob(b))
		})
	}
}
