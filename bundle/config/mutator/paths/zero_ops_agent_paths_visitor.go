package paths

import (
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/structs/structpath"
)

func VisitZeroOpsAgentPaths(root *config.Root, fn VisitFunc) error {
	for _, name := range sortedKeys(root.Resources.ZeroOpsAgents) {
		a := root.Resources.ZeroOpsAgents[name]
		if a == nil {
			continue
		}
		if err := visit(fn, visitArgs{
			owner: a,
			field: "custom_instructions_path",
			value: &a.CustomInstructionsPath,
			mode:  TranslateModeFile,
			path:  structpath.NewPath(resourcePath("zero_ops_agents", name), "custom_instructions_path"),
		}); err != nil {
			return err
		}
	}
	return nil
}
