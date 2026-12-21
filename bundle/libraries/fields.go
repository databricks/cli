package libraries

import (
	"maps"
	"slices"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/databricks-sdk-go/service/compute"
	"github.com/databricks/databricks-sdk-go/service/jobs"
)

// The fields of the configuration that hold the path of a library. field_patterns.go
// lists the same fields as patterns; keep the two in sync.
//
// The pointers are into the typed configuration and are valid until it is next
// converted, which happens when a mutator returns.

// libraryList is one list of libraries: of a task, of the task of a for_each_task, or
// of a cluster.
type libraryList struct {
	path *structpath.PathNode
	libs *[]compute.Library
}

// dependencyList is the dependencies of one environment of a job or of a pipeline.
type dependencyList struct {
	path *structpath.PathNode
	deps *[]string
}

// pathField is one string of the configuration that holds the path of a library.
type pathField struct {
	path  *structpath.PathNode
	value *string
}

// forEachTask calls fn for every task of every job, or with nested for the task of
// every for_each_task, with the path of the task. Jobs are visited in the order of
// their keys.
func forEachTask(r *config.Resources, nested bool, fn func(path *structpath.PathNode, task *jobs.Task)) {
	for _, key := range slices.Sorted(maps.Keys(r.Jobs)) {
		job := r.Jobs[key]
		if job == nil {
			continue
		}
		for i := range job.Tasks {
			task := &job.Tasks[i]
			path := structpath.NewPath(nil, "resources", "jobs", key, "tasks", i)
			if nested {
				if task.ForEachTask == nil {
					continue
				}
				task = &task.ForEachTask.Task
				path = structpath.NewPath(path, "for_each_task", "task")
			}
			fn(path, task)
		}
	}
}

func taskLibraries(r *config.Resources, nested bool) []libraryList {
	var out []libraryList
	forEachTask(r, nested, func(path *structpath.PathNode, task *jobs.Task) {
		if len(task.Libraries) > 0 {
			out = append(out, libraryList{structpath.NewPath(path, "libraries"), &task.Libraries})
		}
	})
	return out
}

func clusterLibraries(r *config.Resources) []libraryList {
	var out []libraryList
	for _, key := range slices.Sorted(maps.Keys(r.Clusters)) {
		cluster := r.Clusters[key]
		if cluster != nil && len(cluster.Libraries) > 0 {
			out = append(out, libraryList{structpath.NewPath(nil, "resources", "clusters", key, "libraries"), &cluster.Libraries})
		}
	}
	return out
}

func jobEnvironmentDependencies(r *config.Resources) []dependencyList {
	var out []dependencyList
	for _, key := range slices.Sorted(maps.Keys(r.Jobs)) {
		job := r.Jobs[key]
		if job == nil {
			continue
		}
		for i := range job.Environments {
			spec := job.Environments[i].Spec
			if spec != nil && len(spec.Dependencies) > 0 {
				path := structpath.NewPath(nil, "resources", "jobs", key, "environments", i, "spec", "dependencies")
				out = append(out, dependencyList{path, &spec.Dependencies})
			}
		}
	}
	return out
}

// pipelineEnvironmentDependencies returns the dependencies of the environment of every
// pipeline, or with testing those of its testing environment.
func pipelineEnvironmentDependencies(r *config.Resources, testing bool) []dependencyList {
	var out []dependencyList
	for _, key := range slices.Sorted(maps.Keys(r.Pipelines)) {
		pipeline := r.Pipelines[key]
		if pipeline == nil {
			continue
		}
		path := structpath.NewPath(nil, "resources", "pipelines", key)
		var deps *[]string
		if testing {
			if pipeline.Testing == nil || pipeline.Testing.Environment == nil {
				continue
			}
			deps = &pipeline.Testing.Environment.Dependencies
			path = structpath.NewPath(path, "testing", "environment", "dependencies")
		} else {
			if pipeline.Environment == nil {
				continue
			}
			deps = &pipeline.Environment.Dependencies
			path = structpath.NewPath(path, "environment", "dependencies")
		}
		if len(*deps) > 0 {
			out = append(out, dependencyList{path, deps})
		}
	}
	return out
}

// localLibraryFields returns the whl and jar fields of the libraries and the
// environment dependencies that hold a local path.
func localLibraryFields(r *config.Resources) []pathField {
	var out []pathField
	libraries := func(lists []libraryList) {
		for _, field := range []string{"whl", "jar"} {
			for _, list := range lists {
				for i := range *list.libs {
					lib := &(*list.libs)[i]
					value := &lib.Whl
					if field == "jar" {
						value = &lib.Jar
					}
					if IsLibraryLocal(*value) {
						out = append(out, pathField{structpath.NewPath(list.path, i, field), value})
					}
				}
			}
		}
	}
	dependencies := func(lists []dependencyList) {
		for _, list := range lists {
			for i := range *list.deps {
				value := &(*list.deps)[i]
				if IsEnvironmentDependencyLocal(*value) {
					out = append(out, pathField{structpath.NewIndex(list.path, i), value})
				}
			}
		}
	}
	libraries(taskLibraries(r, false))
	libraries(taskLibraries(r, true))
	libraries(clusterLibraries(r))
	dependencies(jobEnvironmentDependencies(r))
	dependencies(pipelineEnvironmentDependencies(r, false))
	dependencies(pipelineEnvironmentDependencies(r, true))
	return out
}

// localCodeSources returns the code_source_path fields of the AI Runtime tasks that
// hold a local path.
func localCodeSources(r *config.Resources) []pathField {
	var out []pathField
	for _, nested := range []bool{false, true} {
		forEachTask(r, nested, func(path *structpath.PathNode, task *jobs.Task) {
			if task.AiRuntimeTask != nil && IsLibraryLocal(task.AiRuntimeTask.CodeSourcePath) {
				path = structpath.NewPath(path, "ai_runtime_task", "code_source_path")
				out = append(out, pathField{path, &task.AiRuntimeTask.CodeSourcePath})
			}
		})
	}
	return out
}
