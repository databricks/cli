package libraries

import (
	"slices"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/databricks-sdk-go/service/compute"
	"github.com/databricks/databricks-sdk-go/service/jobs"
)

func findAllTasks(b *bundle.Bundle) map[string]([]jobs.Task) {
	r := b.Config.Resources
	result := make(map[string]([]jobs.Task), 0)
	for k := range b.Config.Resources.Jobs {
		result[k] = append(result[k], r.Jobs[k].Tasks...)
	}

	return result
}

func FindAllEnvironments(jobsByKey map[string]*resources.Job) map[string]([]jobs.JobEnvironment) {
	jobEnvs := make(map[string]([]jobs.JobEnvironment), 0)
	for jobKey, job := range jobsByKey {
		if len(job.Environments) == 0 {
			continue
		}

		jobEnvs[jobKey] = job.Environments
	}

	return jobEnvs
}

func isEnvsWithLocalLibraries(envs []jobs.JobEnvironment) bool {
	for _, e := range envs {
		if e.Spec == nil {
			continue
		}

		if slices.ContainsFunc(e.Spec.Dependencies, IsEnvironmentDependencyLocal) {
			return true
		}
	}

	return false
}

// FindTasksWithLocalLibraries returns every job task with a local library, every task of a
// job whose environments have local dependencies, and the task inside a for_each_task when
// it has a local wheel, so that a wheel used only there is built too. As for a top-level task,
// that includes a prebuilt wheel: with a setup.py in the bundle root and no artifacts section,
// the build then runs and its failure fails the command. A task may appear more than once;
// callers only check whether the list is empty.
func FindTasksWithLocalLibraries(b *bundle.Bundle) []jobs.Task {
	var allTasks []jobs.Task
	for _, jobTasks := range FindTasksWithLocalLibrariesByJob(b) {
		allTasks = append(allTasks, jobTasks...)
	}
	for _, jobTasks := range findAllTasks(b) {
		for _, task := range jobTasks {
			if task.ForEachTask != nil && hasLocalWheel(task.ForEachTask.Task) {
				allTasks = append(allTasks, task.ForEachTask.Task)
			}
		}
	}
	return allTasks
}

// hasLocalWheel reports whether the task has a local wheel library. For the task inside a
// for_each_task only a wheel counts, which is narrower than for a top-level task: a local jar
// or egg there is not built by setup.py, so it does not start the implicit build.
func hasLocalWheel(task jobs.Task) bool {
	return slices.ContainsFunc(task.Libraries, func(l compute.Library) bool {
		return l.Whl != "" && IsLibraryLocal(l.Whl)
	})
}

// FindTasksWithLocalLibrariesByJob returns the top-level tasks with local libraries keyed by
// job, for callers that need the task's own job (for example to resolve its job_cluster_key).
// Unlike FindTasksWithLocalLibraries it leaves out the task inside a for_each_task: its
// caller, the DBR check, points users at python_wheel_wrapper, which does not wrap that task.
func FindTasksWithLocalLibrariesByJob(b *bundle.Bundle) map[string][]jobs.Task {
	return TasksWithLocalLibrariesByJob(b.Config.Resources.Jobs)
}

// TasksWithLocalLibrariesByJob is FindTasksWithLocalLibrariesByJob for the jobs of a configuration.
func TasksWithLocalLibrariesByJob(jobsByKey map[string]*resources.Job) map[string][]jobs.Task {
	envs := FindAllEnvironments(jobsByKey)

	result := make(map[string][]jobs.Task)
	for k, job := range jobsByKey {
		for i := range job.Tasks {
			task := job.Tasks[i]
			if IsTaskWithLocalLibraries(task) {
				result[k] = append(result[k], task)
			}
		}

		if envs[k] != nil && isEnvsWithLocalLibraries(envs[k]) {
			result[k] = append(result[k], job.Tasks...)
		}
	}

	return result
}

func IsTaskWithLocalLibraries(task jobs.Task) bool {
	for _, l := range task.Libraries {
		p, err := libraryPath(&l)
		// If there's an error, skip the library because it's not of supported type
		if err != nil {
			continue
		}
		if IsLibraryLocal(p) {
			return true
		}
	}

	return false
}

func IsTaskWithWorkspaceLibraries(task jobs.Task) bool {
	for _, l := range task.Libraries {
		if IsWorkspaceLibrary(&l) {
			return true
		}
	}

	return false
}
