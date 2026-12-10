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
// to their specialized command constructors. NewGenerateCommands sorts its returned slice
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

// NewGenerateCommands returns the "bundle generate" subcommands of all
// declarative resources, ordered by resource key.
func NewGenerateCommands() []*cobra.Command {
	descriptions := config.SupportedResources()
	var commands []*cobra.Command
	for _, resourceKey := range slices.Sorted(maps.Keys(dresources.SupportedResources)) {
		if resourceKey == "job_runs" || resourceKey == "internal_immutable_snapshots" || strings.Contains(resourceKey, ".") {
			continue
		}
		var command *cobra.Command
		if newCommand, ok := generatorCommands[resourceKey]; ok {
			command = newCommand()
		} else {
			command = newResourceCommand(resourceKey, descriptions[resourceKey])
		}
		command.Aliases = append(command.Aliases, resourceKey)
		commands = append(commands, command)
	}
	return commands
}
