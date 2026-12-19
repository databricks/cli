package config

import (
	"slices"

	"github.com/databricks/cli/libs/dyn"
)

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

// A LibraryPattern pairs the config path of a library field with the check that
// classifies a value at it as a local library. Environment dependencies also accept
// package specs, which must be sent unchanged, so they get a stricter check than
// wheel and jar paths.
type LibraryPattern struct {
	Pattern dyn.Pattern
	IsLocal func(string) bool
}

// LibraryFieldPatterns are the config paths of the library fields, with the check that
// classifies each value as a local library. The build points the local ones at these
// fields to the uploaded location. The AI Runtime task's code_source_path is also
// uploaded (see LibraryUploadPatterns) but is not among these fields, because it is
// not checked for same-name duplicates.
var LibraryFieldPatterns = []LibraryPattern{
	{TaskLibrariesPattern.Append(dyn.AnyIndex(), dyn.Key("whl")), IsLibraryLocal},
	{TaskLibrariesPattern.Append(dyn.AnyIndex(), dyn.Key("jar")), IsLibraryLocal},
	{ForEachTaskLibrariesPattern.Append(dyn.AnyIndex(), dyn.Key("whl")), IsLibraryLocal},
	{ForEachTaskLibrariesPattern.Append(dyn.AnyIndex(), dyn.Key("jar")), IsLibraryLocal},
	{ClusterLibrariesPattern.Append(dyn.AnyIndex(), dyn.Key("whl")), IsLibraryLocal},
	{ClusterLibrariesPattern.Append(dyn.AnyIndex(), dyn.Key("jar")), IsLibraryLocal},
	{EnvDepsPattern.Append(dyn.AnyIndex()), IsEnvironmentDependencyLocal},
	{PipelineEnvDepsPattern.Append(dyn.AnyIndex()), IsEnvironmentDependencyLocal},
	{PipelineTestingEnvDepsPattern.Append(dyn.AnyIndex()), IsEnvironmentDependencyLocal},
}

// LibraryUploadPatterns are the config paths of the local libraries that ReplaceWithRemotePath uploads and
// rewrites to the uploaded location: the library fields, plus the AI Runtime task's
// code_source_path, which is a local archive (typically an artifact-built .tar.gz)
// that must be uploaded and referenced by its remote path, exactly like a wheel or
// jar library.
var LibraryUploadPatterns = append(slices.Clone(LibraryFieldPatterns),
	LibraryPattern{AiRuntimeCodeSourcePattern, IsLibraryLocal},
	LibraryPattern{ForEachAiRuntimeCodeSourcePattern, IsLibraryLocal},
)
