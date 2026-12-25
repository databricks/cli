package paths

import (
	"slices"
	"strings"

	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/dynvar"
)

type jobRewritePattern struct {
	pattern     dyn.Pattern
	mode        TranslateMode
	skipRewrite func(string) bool
}

func noSkipRewrite(string) bool {
	return false
}

// isEmptyOrResourceReference reports values of a library field that are left unchanged:
// an empty value, or one built on a resource reference such as
// "${resources.volumes.v.volume_path}/lib.jar", which resolves to a remote path.
// Other references, such as ${artifacts...}, resolve only in the build and can
// still name a local file.
func isEmptyOrResourceReference(s string) bool {
	if s == "" {
		return true
	}
	if !dynvar.ContainsVariableReference(s) {
		return false
	}
	ref, ok := dynvar.NewRef(dyn.V(s))
	return ok && slices.ContainsFunc(ref.References(), func(r string) bool {
		return strings.HasPrefix(r, "resources.")
	})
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

	for _, block := range sqlConditionBlockPatterns() {
		newValue, err = dyn.MapByPattern(newValue, block, func(p dyn.Path, v dyn.Value) (dyn.Value, error) {
			return mapUnlessReference(v, p, sqlConditionFilePath, func(p dyn.Path, v dyn.Value) (dyn.Value, error) {
				return fn(p, TranslateModeFile, v)
			})
		})
		if err != nil {
			return dyn.InvalidValue, err
		}
	}

	return newValue, nil
}

var sqlConditionFilePath = dyn.NewPath(dyn.Key("sql_condition"), dyn.Key("file"), dyn.Key("path"))

func sqlConditionBlockPatterns() []dyn.Pattern {
	job := dyn.NewPattern(dyn.Key("resources"), dyn.Key("jobs"), dyn.AnyKey())
	return []dyn.Pattern{
		job.Append(dyn.Key("schedule")),
		job.Append(dyn.Key("trigger")),
		job.Append(dyn.Key("triggers"), dyn.AnyIndex()),
	}
}

// mapUnlessReference applies fn to the value at rel inside v. It leaves v unchanged if a
// block on the way is a pure reference (e.g. "${resources.jobs.base.trigger}"): references
// to resources are resolved after paths are translated, and the referenced block has its
// own paths translated where it is defined.
func mapUnlessReference(v dyn.Value, p, rel dyn.Path, fn dyn.MapFunc) (dyn.Value, error) {
	if len(rel) == 0 {
		return fn(p, v)
	}
	if s, ok := v.AsString(); ok && dynvar.IsPureVariableReference(s) {
		return v, nil
	}
	return dyn.MapByPath(v, rel[:1], func(_ dyn.Path, child dyn.Value) (dyn.Value, error) {
		return mapUnlessReference(child, p.Append(rel[0]), rel[1:], fn)
	})
}
