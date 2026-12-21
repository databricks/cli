package libraries

import (
	"github.com/databricks/cli/libs/dyn"
)

// The fields of fields.go as patterns, for [FieldPatterns].

var taskLibrariesPattern = dyn.NewPattern(
	dyn.Key("resources"),
	dyn.Key("jobs"),
	dyn.AnyKey(),
	dyn.Key("tasks"),
	dyn.AnyIndex(),
	dyn.Key("libraries"),
)

var forEachTaskLibrariesPattern = dyn.NewPattern(
	dyn.Key("resources"),
	dyn.Key("jobs"),
	dyn.AnyKey(),
	dyn.Key("tasks"),
	dyn.AnyIndex(),
	dyn.Key("for_each_task"),
	dyn.Key("task"),
	dyn.Key("libraries"),
)

var aiRuntimeCodeSourcePattern = dyn.NewPattern(
	dyn.Key("resources"),
	dyn.Key("jobs"),
	dyn.AnyKey(),
	dyn.Key("tasks"),
	dyn.AnyIndex(),
	dyn.Key("ai_runtime_task"),
	dyn.Key("code_source_path"),
)

var forEachAiRuntimeCodeSourcePattern = dyn.NewPattern(
	dyn.Key("resources"),
	dyn.Key("jobs"),
	dyn.AnyKey(),
	dyn.Key("tasks"),
	dyn.AnyIndex(),
	dyn.Key("for_each_task"),
	dyn.Key("task"),
	dyn.Key("ai_runtime_task"),
	dyn.Key("code_source_path"),
)

var envDepsPattern = dyn.NewPattern(
	dyn.Key("resources"),
	dyn.Key("jobs"),
	dyn.AnyKey(),
	dyn.Key("environments"),
	dyn.AnyIndex(),
	dyn.Key("spec"),
	dyn.Key("dependencies"),
)

var pipelineEnvDepsPattern = dyn.NewPattern(
	dyn.Key("resources"),
	dyn.Key("pipelines"),
	dyn.AnyKey(),
	dyn.Key("environment"),
	dyn.Key("dependencies"),
)

var pipelineTestingEnvDepsPattern = dyn.NewPattern(
	dyn.Key("resources"),
	dyn.Key("pipelines"),
	dyn.AnyKey(),
	dyn.Key("testing"),
	dyn.Key("environment"),
	dyn.Key("dependencies"),
)

var clusterLibrariesPattern = dyn.NewPattern(
	dyn.Key("resources"),
	dyn.Key("clusters"),
	dyn.AnyKey(),
	dyn.Key("libraries"),
)

// FieldPatterns returns the fields that hold library paths, which the build points at
// the uploaded libraries.
func FieldPatterns() []dyn.Pattern {
	return []dyn.Pattern{
		taskLibrariesPattern,
		forEachTaskLibrariesPattern,
		aiRuntimeCodeSourcePattern,
		forEachAiRuntimeCodeSourcePattern,
		envDepsPattern,
		pipelineEnvDepsPattern,
		pipelineTestingEnvDepsPattern,
		clusterLibrariesPattern,
	}
}

var clusterPolicyLibrariesPattern = dyn.NewPattern(
	dyn.Key("resources"),
	dyn.Key("cluster_policies"),
	dyn.AnyKey(),
	dyn.Key("libraries"),
)

// LibraryListPatterns returns the fields that hold lists of compute.Library entries.
// Cluster policy libraries are not uploaded or expanded, so only validation uses them.
func LibraryListPatterns() []dyn.Pattern {
	return []dyn.Pattern{
		taskLibrariesPattern,
		forEachTaskLibrariesPattern,
		clusterLibrariesPattern,
		clusterPolicyLibrariesPattern,
	}
}
