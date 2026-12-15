package paths

import (
	"github.com/databricks/cli/libs/dyn"
)

// VisitViewPaths visits the file_path of every view and metric view.
func VisitViewPaths(value dyn.Value, fn VisitFunc) (dyn.Value, error) {
	for _, group := range []string{"views", "metric_views"} {
		pattern := dyn.NewPattern(
			dyn.Key("resources"),
			dyn.Key(group),
			dyn.AnyKey(),
			dyn.Key("file_path"),
		)

		var err error
		value, err = dyn.MapByPattern(value, pattern, func(path dyn.Path, value dyn.Value) (dyn.Value, error) {
			return fn(path, TranslateModeLocalRelative, value)
		})
		if err != nil {
			return dyn.InvalidValue, err
		}
	}
	return value, nil
}
