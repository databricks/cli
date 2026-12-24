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

	task7 := jobs.Task{
		AiRuntimeTask: &jobs.AiRuntimeTask{
			CodeSourcePath: "code.tgz",
		},
	}
	task8 := jobs.Task{
		ForEachTask: &jobs.ForEachTask{
			Task: jobs.Task{
				AiRuntimeTask: &jobs.AiRuntimeTask{
					CodeSourcePath: "code.tgz",
				},
			},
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
			task7,
			task8,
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
		dyn.MustPathFromString("resources.jobs.job0.tasks[7].ai_runtime_task.code_source_path"),
		dyn.MustPathFromString("resources.jobs.job0.tasks[8].for_each_task.task.ai_runtime_task.code_source_path"),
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
						task(map[string]dyn.Value{"ai_runtime_task": dyn.V(map[string]dyn.Value{"code_source_path": dyn.V("code.tgz")})}),
						task(map[string]dyn.Value{"ai_runtime_task": dyn.V(map[string]dyn.Value{"code_source_path": dyn.V("")})}),
						task(map[string]dyn.Value{"ai_runtime_task": dyn.V(map[string]dyn.Value{"code_source_path": dyn.V("${resources.volumes.v.volume_path}/code.tgz")})}),
						task(map[string]dyn.Value{"libraries": dyn.V([]dyn.Value{
							dyn.V(map[string]dyn.Value{"jar": dyn.V("${resources.volumes.v.volume_path}/lib.jar")}),
							dyn.V(map[string]dyn.Value{"jar": dyn.V("dist/lib.jar")}),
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
		dyn.MustPathFromString("resources.jobs.job0.tasks[0].ai_runtime_task.code_source_path"),
		dyn.MustPathFromString("resources.jobs.job0.tasks[3].libraries[1].jar"),
		dyn.MustPathFromString("resources.jobs.job0.tasks[3].libraries[2].whl"),
	}
	assert.ElementsMatch(t, expected, actual)
}
