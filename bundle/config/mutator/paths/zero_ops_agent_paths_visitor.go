package paths

import (
	"github.com/databricks/cli/libs/dyn"
)

func VisitZeroOpsAgentPaths(value dyn.Value, fn VisitFunc) (dyn.Value, error) {
	pattern := dyn.NewPattern(
		dyn.Key("resources"),
		dyn.Key("zero_ops_agents"),
		dyn.AnyKey(),
		dyn.Key("custom_instructions_path"),
	)

	return dyn.MapByPattern(value, pattern, func(path dyn.Path, value dyn.Value) (dyn.Value, error) {
		return fn(path, TranslateModeFile, value)
	})
}
