package paths

import (
	"github.com/databricks/cli/libs/dyn"
)

type jobRewritePattern struct {
	pattern     dyn.Pattern
	mode        TranslateMode
	skipRewrite func(string) bool
}

func noSkipRewrite(string) bool {
	return false
}

func jobTaskRewritePatterns(base dyn.Pattern) []jobRewritePattern {
	return []jobRewritePattern{
		{
			base.Append(dyn.Key("notebook_task"), dyn.Key("notebook_path")),
			TranslateModeNotebook,
			noSkipRewrite,
		},
		{
			base.Append(dyn.Key("spark_python_task"), dyn.Key("python_file")),
			TranslateModeFile,
			noSkipRewrite,
		},
		{
			base.Append(dyn.Key("dbt_task"), dyn.Key("project_directory")),
			TranslateModeDirectory,
			noSkipRewrite,
		},
		{
			base.Append(dyn.Key("sql_task"), dyn.Key("file"), dyn.Key("path")),
			TranslateModeFile,
			noSkipRewrite,
		},
		{
			base.Append(dyn.Key("alert_task"), dyn.Key("workspace_path")),
			TranslateModeFile,
			noSkipRewrite,
		},
		{
			base.Append(dyn.Key("libraries"), dyn.AnyIndex(), dyn.Key("requirements")),
			TranslateModeFile,
			noSkipRewrite,
		},
		{
			// The AI Runtime task runs this bash script on each node; the backend
			// reads it as a workspace file, so translate the local path to its
			// remote (or immutable-snapshot) location like any other file.
			base.Append(dyn.Key("ai_runtime_task"), dyn.Key("deployments"), dyn.AnyIndex(), dyn.Key("command_path")),
			TranslateModeFile,
			noSkipRewrite,
		},
	}
}

func jobRewritePatterns() []jobRewritePattern {
	// Task-level base pattern for all jobs.
	base := dyn.NewPattern(
		dyn.Key("resources"),
		dyn.Key("jobs"),
		dyn.AnyKey(),
		dyn.Key("tasks"),
		dyn.AnyIndex(),
	)

	taskPatterns := jobTaskRewritePatterns(base)
	forEachPatterns := jobTaskRewritePatterns(base.Append(dyn.Key("for_each_task"), dyn.Key("task")))
	patterns := append(taskPatterns, forEachPatterns...)
	return append(patterns,
		jobRewritePattern{
			dyn.NewPattern(
				dyn.Key("resources"),
				dyn.Key("jobs"),
				dyn.AnyKey(),
				dyn.Key("environment_variables"),
				dyn.AnyIndex(),
				dyn.Key("spec"),
				dyn.Key("files"),
				dyn.AnyIndex(),
			),
			TranslateModeFile,
			noSkipRewrite,
		},
		jobRewritePattern{
			dyn.NewPattern(
				dyn.Key("resources"),
				dyn.Key("jobs"),
				dyn.AnyKey(),
				dyn.Key("schedule"),
				dyn.Key("sql_condition"),
				dyn.Key("file"),
				dyn.Key("path"),
			),
			TranslateModeFile,
			noSkipRewrite,
		},
		jobRewritePattern{
			dyn.NewPattern(
				dyn.Key("resources"),
				dyn.Key("jobs"),
				dyn.AnyKey(),
				dyn.Key("trigger"),
				dyn.Key("sql_condition"),
				dyn.Key("file"),
				dyn.Key("path"),
			),
			TranslateModeFile,
			noSkipRewrite,
		},
		jobRewritePattern{
			dyn.NewPattern(
				dyn.Key("resources"),
				dyn.Key("jobs"),
				dyn.AnyKey(),
				dyn.Key("triggers"),
				dyn.AnyIndex(),
				dyn.Key("sql_condition"),
				dyn.Key("file"),
				dyn.Key("path"),
			),
			TranslateModeFile,
			noSkipRewrite,
		},
		// Environment-level pattern for all jobs.
		jobRewritePattern{
			dyn.NewPattern(
				dyn.Key("resources"),
				dyn.Key("jobs"),
				dyn.AnyKey(),
				dyn.Key("environments"),
				dyn.AnyIndex(),
				dyn.Key("spec"),
				dyn.Key("project_environment"),
			),
			TranslateModeFile,
			noSkipRewrite,
		},
	)
}

// VisitJobPaths visits all paths in job resources and applies a function to each path.
func VisitJobPaths(value dyn.Value, fn VisitFunc) (dyn.Value, error) {
	var err error
	newValue := value

	for _, rewritePattern := range jobRewritePatterns() {
		newValue, err = dyn.MapByPattern(newValue, rewritePattern.pattern, func(p dyn.Path, v dyn.Value) (dyn.Value, error) {
			if rewritePattern.skipRewrite(v.MustString()) {
				return v, nil
			}

			return fn(p, rewritePattern.mode, v)
		})
		if err != nil {
			return dyn.InvalidValue, err
		}
	}

	return newValue, nil
}
