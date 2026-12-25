package paths

import (
	"testing"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/databricks-sdk-go/service/compute"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestVisitJobLibrariesPaths(t *testing.T) {
	task0 := jobs.Task{
		NotebookTask: &jobs.NotebookTask{
			NotebookPath: "abc",
		},
	}
	task1 := jobs.Task{
		SparkPythonTask: &jobs.SparkPythonTask{
			PythonFile: "abc",
		},
	}
	task2 := jobs.Task{
		DbtTask: &jobs.DbtTask{
			ProjectDirectory: "abc",
		},
	}
	task3 := jobs.Task{
		SqlTask: &jobs.SqlTask{
			File: &jobs.SqlTaskFile{
				Path: "abc",
			},
		},
	}
	task4 := jobs.Task{
		Libraries: []compute.Library{
			{Whl: "dist/foo.whl"},
		},
	}
	task5 := jobs.Task{
		Libraries: []compute.Library{
			{Jar: "dist/foo.jar"},
		},
	}
	task6 := jobs.Task{
		Libraries: []compute.Library{
			{Requirements: "requirements.txt"},
		},
	}

	job0 := &resources.Job{
		Tasks: []jobs.Task{
			task0,
			task1,
			task2,
			task3,
			task4,
			task5,
			task6,
		},
	}

	root := config.Root{
		Resources: config.Resources{
			Jobs: map[string]*resources.Job{
				"job0": job0,
			},
		},
	}

	actual := collectVisitedPaths(t, root, VisitJobLibrariesPaths)
	expected := []dyn.Path{
		dyn.MustPathFromString("resources.jobs.job0.tasks[4].libraries[0].whl"),
		dyn.MustPathFromString("resources.jobs.job0.tasks[5].libraries[0].jar"),
	}

	assert.ElementsMatch(t, expected, actual)
}

func TestVisitJobLibrariesPaths_environments(t *testing.T) {
	environment0 := jobs.JobEnvironment{
		Spec: &compute.Environment{
			Dependencies: []string{
				"dist_0/*.whl",
				"dist_1/*.whl",
			},
		},
	}
	job0 := &resources.Job{
		Environments: []jobs.JobEnvironment{
			environment0,
		},
	}

	root := config.Root{
		Resources: config.Resources{
			Jobs: map[string]*resources.Job{
				"job0": job0,
			},
		},
	}

	actual := collectVisitedPaths(t, root, VisitJobLibrariesPaths)
	expected := []dyn.Path{
		dyn.MustPathFromString("resources.jobs.job0.environments[0].spec.dependencies[0]"),
		dyn.MustPathFromString("resources.jobs.job0.environments[0].spec.dependencies[1]"),
	}

	assert.ElementsMatch(t, expected, actual)
}

func TestVisitJobLibrariesPathsSkipsValuesThatAreNotLocalPaths(t *testing.T) {
	task := func(m map[string]dyn.Value) dyn.Value { return dyn.V(m) }
	root := dyn.V(map[string]dyn.Value{
		"resources": dyn.V(map[string]dyn.Value{
			"jobs": dyn.V(map[string]dyn.Value{
				"job0": dyn.V(map[string]dyn.Value{
					"tasks": dyn.V([]dyn.Value{
						task(map[string]dyn.Value{"libraries": dyn.V([]dyn.Value{
							dyn.V(map[string]dyn.Value{"jar": dyn.V("${resources.volumes.v.volume_path}/lib.jar")}),
							dyn.V(map[string]dyn.Value{"jar": dyn.V("dist/lib.jar")}),
							dyn.V(map[string]dyn.Value{"jar": dyn.V("")}),
							// Resolved in the build, and can name a local file.
							dyn.V(map[string]dyn.Value{"whl": dyn.V("${artifacts.whl.path}/dist/pkg.whl")}),
						})}),
					}),
				}),
			}),
		}),
	})

	var actual []dyn.Path
	_, err := VisitJobLibrariesPaths(root, func(p dyn.Path, mode TranslateMode, v dyn.Value) (dyn.Value, error) {
		actual = append(actual, p)
		return v, nil
	})
	require.NoError(t, err)

	expected := []dyn.Path{
		dyn.MustPathFromString("resources.jobs.job0.tasks[0].libraries[1].jar"),
		dyn.MustPathFromString("resources.jobs.job0.tasks[0].libraries[3].whl"),
	}
	assert.ElementsMatch(t, expected, actual)
}
