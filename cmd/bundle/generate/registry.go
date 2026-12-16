package generate

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/spf13/cobra"
)

// generatorCommands maps the resource keys under "resources:" in databricks.yml
// to their command constructors. NewGenerateCommands sorts its returned slice
// by these keys, independent of registration order.
var generatorCommands = map[string]func() *cobra.Command{}

// registerGenerator adds a "bundle generate" subcommand for the resource type
// with the given key. Call it from the generator's file in func init().
func registerGenerator(resourceKey string, newCommand func() *cobra.Command) {
	if _, ok := generatorCommands[resourceKey]; ok {
		panic(fmt.Sprintf("generator for %q registered twice", resourceKey))
	}
	generatorCommands[resourceKey] = newCommand
}

// NewGenerateCommands returns a "bundle generate" subcommand for every bundle
// resource type, ordered by resource key: the registered generator where there
// is one, else the generic command. Each command also answers to its resource
// key ("catalogs"), so callers that hold a key from deployment state can address
// it without a singular/plural mapping.
func NewGenerateCommands() []*cobra.Command {
	descriptions := config.SupportedResources()
	var cmds []*cobra.Command
	for _, resourceKey := range slices.Sorted(maps.Keys(dresources.SupportedResources)) {
		// Permissions and grants ("jobs.permissions") are not standalone resources.
		if notGenerated[resourceKey] || strings.Contains(resourceKey, ".") {
			continue
		}
		var cmd *cobra.Command
		if newCommand, ok := generatorCommands[resourceKey]; ok {
			cmd = newCommand()
			if name, ok := generatorIDFlags[resourceKey]; ok {
				aliasFlag(cmd, idFlag, name)
			}
		} else {
			cmd = newResourceCommand(resourceKey, descriptions[resourceKey])
		}
		cmd.Aliases = append(cmd.Aliases, resourceKey)
		cmds = append(cmds, cmd)
	}
	return cmds
}
