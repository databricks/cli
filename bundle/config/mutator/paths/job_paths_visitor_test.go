package paths

import (
	"testing"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/databricks-sdk-go/service/compute"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/stretchr/testify/assert"
)

func TestVisitJobPaths(t *testing.T) {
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
		AlertTask: &jobs.AlertTask{
			WorkspacePath: "abc",
		},
	}
	task8 := jobs.Task{
		AiRuntimeTask: &jobs.AiRuntimeTask{
			Deployments: []jobs.DeploymentSpec{
				{CommandPath: "abc"},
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

	actual := collectVisitedPaths(t, root, VisitJobPaths)
	expected := []dyn.Path{
		dyn.MustPathFromString("resources.jobs.job0.tasks[0].notebook_task.notebook_path"),
		dyn.MustPathFromString("resources.jobs.job0.tasks[1].spark_python_task.python_file"),
		dyn.MustPathFromString("resources.jobs.job0.tasks[2].dbt_task.project_directory"),
		dyn.MustPathFromString("resources.jobs.job0.tasks[3].sql_task.file.path"),
		dyn.MustPathFromString("resources.jobs.job0.tasks[6].libraries[0].requirements"),
		dyn.MustPathFromString("resources.jobs.job0.tasks[7].alert_task.workspace_path"),
		dyn.MustPathFromString("resources.jobs.job0.tasks[8].ai_runtime_task.deployments[0].command_path"),
	}

	assert.ElementsMatch(t, expected, actual)
}

func TestVisitJobPaths_environments(t *testing.T) {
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
			{Spec: &compute.Environment{ProjectEnvironment: "../pyproject.toml"}},
			{Spec: &compute.Environment{ProjectEnvironment: "/Workspace/shared/pyproject.toml"}},
		},
	}

	root := config.Root{
		Resources: config.Resources{
			Jobs: map[string]*resources.Job{
				"job0": job0,
			},
		},
	}

	actual := collectVisitedPaths(t, root, VisitJobPaths)
	expected := []dyn.Path{
		dyn.MustPathFromString("resources.jobs.job0.environments[1].spec.project_environment"),
		dyn.MustPathFromString("resources.jobs.job0.environments[2].spec.project_environment"),
	}

	assert.ElementsMatch(t, expected, actual)
}

func TestVisitJobPaths_environmentVariables(t *testing.T) {
	job0 := &resources.Job{
		EnvironmentVariables: []jobs.JobEnvironmentVariables{
			{
				EnvironmentVariablesKey: "default",
				Spec: &jobs.JobEnvironmentVariablesSpec{
					Files: []string{
						"./a.env",
						"./b.env",
					},
				},
			},
		},
	}

	root := config.Root{
		Resources: config.Resources{
			Jobs: map[string]*resources.Job{
				"job0": job0,
			},
		},
	}

	actual := collectVisitedPaths(t, root, VisitJobPaths)
	expected := []dyn.Path{
		dyn.MustPathFromString("resources.jobs.job0.environment_variables[0].spec.files[0]"),
		dyn.MustPathFromString("resources.jobs.job0.environment_variables[0].spec.files[1]"),
	}

	assert.ElementsMatch(t, expected, actual)
}

func TestVisitJobPaths_sqlCondition(t *testing.T) {
	job0 := &resources.Job{
		Schedule: &jobs.CronSchedule{
			SqlCondition: &jobs.SqlConditionConfiguration{
				File: &jobs.SqlConditionFile{Path: "./schedule.sql"},
			},
		},
		Trigger: &jobs.TriggerSettings{
			SqlCondition: &jobs.SqlConditionConfiguration{
				File: &jobs.SqlConditionFile{Path: "./trigger.sql"},
			},
		},
		Triggers: []jobs.TriggerConfiguration{
			{
				SqlCondition: &jobs.SqlConditionConfiguration{
					SqlQueryId: "abc",
				},
			},
			{
				SqlCondition: &jobs.SqlConditionConfiguration{
					File: &jobs.SqlConditionFile{Path: "./triggers.sql"},
				},
			},
		},
	}

	root := config.Root{
		Resources: config.Resources{
			Jobs: map[string]*resources.Job{
				"job0": job0,
			},
		},
	}

	actual := collectVisitedPaths(t, root, VisitJobPaths)
	expected := []dyn.Path{
		dyn.MustPathFromString("resources.jobs.job0.schedule.sql_condition.file.path"),
		dyn.MustPathFromString("resources.jobs.job0.trigger.sql_condition.file.path"),
		dyn.MustPathFromString("resources.jobs.job0.triggers[1].sql_condition.file.path"),
	}

	assert.ElementsMatch(t, expected, actual)
}

func TestVisitJobPaths_foreach(t *testing.T) {
	task0 := jobs.Task{
		ForEachTask: &jobs.ForEachTask{
			Task: jobs.Task{
				NotebookTask: &jobs.NotebookTask{
					NotebookPath: "abc",
				},
			},
		},
	}
	task1 := jobs.Task{
		ForEachTask: &jobs.ForEachTask{
			Task: jobs.Task{
				AlertTask: &jobs.AlertTask{
					WorkspacePath: "abc",
				},
			},
		},
	}
	job0 := &resources.Job{
		Tasks: []jobs.Task{
			task0,
			task1,
		},
	}

	root := config.Root{
		Resources: config.Resources{
			Jobs: map[string]*resources.Job{
				"job0": job0,
			},
		},
	}

	actual := collectVisitedPaths(t, root, VisitJobPaths)
	expected := []dyn.Path{
		dyn.MustPathFromString("resources.jobs.job0.tasks[0].for_each_task.task.notebook_task.notebook_path"),
		dyn.MustPathFromString("resources.jobs.job0.tasks[1].for_each_task.task.alert_task.workspace_path"),
	}

	assert.ElementsMatch(t, expected, actual)
}

func TestVisitJobPaths_sqlConditionWholeBlockReference(t *testing.T) {
	value := dyn.V(map[string]dyn.Value{
		"resources": dyn.V(map[string]dyn.Value{
			"jobs": dyn.V(map[string]dyn.Value{
				"job0": dyn.V(map[string]dyn.Value{
					"schedule": dyn.V("${resources.jobs.base.schedule}"),
					"trigger":  dyn.V("${resources.jobs.base.trigger}"),
					"triggers": dyn.V([]dyn.Value{
						dyn.V(map[string]dyn.Value{
							"sql_condition": dyn.V("${resources.jobs.base.trigger.sql_condition}"),
						}),
					}),
				}),
				"job1": dyn.V(map[string]dyn.Value{
					"triggers": dyn.V("${resources.jobs.base.triggers}"),
				}),
			}),
		}),
	})

	var visited []dyn.Path
	_, err := VisitJobPaths(value, func(p dyn.Path, mode TranslateMode, v dyn.Value) (dyn.Value, error) {
		visited = append(visited, p)
		return v, nil
	})
	assert.NoError(t, err)
	assert.Empty(t, visited)
}
