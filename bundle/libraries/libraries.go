package libraries

import (
	"slices"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/databricks-sdk-go/service/jobs"
)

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

func FindTasksWithLocalLibraries(b *bundle.Bundle) []jobs.Task {
	var allTasks []jobs.Task
	for _, jobTasks := range FindTasksWithLocalLibrariesByJob(b) {
		allTasks = append(allTasks, jobTasks...)
	}
	return allTasks
}

// FindTasksWithLocalLibrariesByJob is FindTasksWithLocalLibraries keyed by job, for callers
// that need the task's own job (for example to resolve its job_cluster_key).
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
