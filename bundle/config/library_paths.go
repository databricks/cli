package config

import "github.com/databricks/cli/libs/dyn"

// The config paths of the library fields. The build points the local libraries at these fields to the
// uploaded location, and the bundle config package has them so that every package that needs them shares one list.

var TaskLibrariesPattern = dyn.NewPattern(
	dyn.Key("resources"),
	dyn.Key("jobs"),
	dyn.AnyKey(),
	dyn.Key("tasks"),
	dyn.AnyIndex(),
	dyn.Key("libraries"),
)

var ForEachTaskLibrariesPattern = dyn.NewPattern(
	dyn.Key("resources"),
	dyn.Key("jobs"),
	dyn.AnyKey(),
	dyn.Key("tasks"),
	dyn.AnyIndex(),
	dyn.Key("for_each_task"),
	dyn.Key("task"),
	dyn.Key("libraries"),
)

var AiRuntimeCodeSourcePattern = dyn.NewPattern(
	dyn.Key("resources"),
	dyn.Key("jobs"),
	dyn.AnyKey(),
	dyn.Key("tasks"),
	dyn.AnyIndex(),
	dyn.Key("ai_runtime_task"),
	dyn.Key("code_source_path"),
)

var ForEachAiRuntimeCodeSourcePattern = dyn.NewPattern(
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

var EnvDepsPattern = dyn.NewPattern(
	dyn.Key("resources"),
	dyn.Key("jobs"),
	dyn.AnyKey(),
	dyn.Key("environments"),
	dyn.AnyIndex(),
	dyn.Key("spec"),
	dyn.Key("dependencies"),
)

var PipelineEnvDepsPattern = dyn.NewPattern(
	dyn.Key("resources"),
	dyn.Key("pipelines"),
	dyn.AnyKey(),
	dyn.Key("environment"),
	dyn.Key("dependencies"),
)

var PipelineTestingEnvDepsPattern = dyn.NewPattern(
	dyn.Key("resources"),
	dyn.Key("pipelines"),
	dyn.AnyKey(),
	dyn.Key("testing"),
	dyn.Key("environment"),
	dyn.Key("dependencies"),
)

var ClusterLibrariesPattern = dyn.NewPattern(
	dyn.Key("resources"),
	dyn.Key("clusters"),
	dyn.AnyKey(),
	dyn.Key("libraries"),
)

// LibraryUploadPatterns are the config paths of the local libraries that ReplaceWithRemotePath uploads and
// rewrites to the uploaded location.
var LibraryUploadPatterns = []dyn.Pattern{
	TaskLibrariesPattern.Append(dyn.AnyIndex(), dyn.Key("whl")),
	TaskLibrariesPattern.Append(dyn.AnyIndex(), dyn.Key("jar")),
	ForEachTaskLibrariesPattern.Append(dyn.AnyIndex(), dyn.Key("whl")),
	ForEachTaskLibrariesPattern.Append(dyn.AnyIndex(), dyn.Key("jar")),
	ClusterLibrariesPattern.Append(dyn.AnyIndex(), dyn.Key("whl")),
	ClusterLibrariesPattern.Append(dyn.AnyIndex(), dyn.Key("jar")),
	EnvDepsPattern.Append(dyn.AnyIndex()),
	PipelineEnvDepsPattern.Append(dyn.AnyIndex()),
	PipelineTestingEnvDepsPattern.Append(dyn.AnyIndex()),
	// The AI Runtime task's code_source_path is a local archive (typically an
	// artifact-built .tar.gz) that must be uploaded and referenced by its remote
	// path, exactly like a wheel or jar library.
	AiRuntimeCodeSourcePattern,
	ForEachAiRuntimeCodeSourcePattern,
}
