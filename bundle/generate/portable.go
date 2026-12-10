package generate

import (
	"slices"

	"github.com/databricks/cli/libs/dyn"
)

func PortableResourceValue(group string, value dyn.Value) (dyn.Value, error) {
	return dyn.Walk(value, func(path dyn.Path, current dyn.Value) (dyn.Value, error) {
		if len(path) != 1 {
			return current, nil
		}
		field := path[0].Key()
		if group == "apps" {
			if field == "compute_size" && current.MustString() == "MEDIUM" || field == "forward_user_access_token" && current.MustBool() {
				return dyn.InvalidValue, dyn.ErrDrop
			}
		}
		if group == "pipelines" && slices.Contains([]string{"storage", "edition", "development"}, field) {
			return dyn.InvalidValue, dyn.ErrDrop
		}
		if slices.Contains([]string{"dashboards", "alerts", "genie_spaces", "genie_agents"}, group) && field == "parent_path" {
			return dyn.InvalidValue, dyn.ErrDrop
		}
		if group == "apps" && field == "lifecycle" {
			lifecycle := dyn.NewMapping()
			for _, pair := range current.MustMap().Pairs() {
				if pair.Key.MustString() != "started" {
					lifecycle.SetLoc(pair.Key.MustString(), pair.Key.Locations(), pair.Value)
				}
			}
			if lifecycle.Len() == 0 {
				return dyn.InvalidValue, dyn.ErrDrop
			}
			return dyn.NewValue(lifecycle, current.Locations()), dyn.ErrSkip
		}
		if field == "permissions" {
			entries := slices.DeleteFunc(slices.Clone(current.MustSequence()), func(entry dyn.Value) bool {
				level, _ := entry.Get("level").AsString()
				return level == "IS_OWNER"
			})
			if len(entries) == 0 {
				return dyn.InvalidValue, dyn.ErrDrop
			}
			return dyn.NewValue(entries, current.Locations()), dyn.ErrSkip
		}
		return current, nil
	})
}
