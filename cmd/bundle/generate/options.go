package generate

import (
	"github.com/databricks/cli/bundle/generate"
	"github.com/databricks/cli/libs/dyn"
	"github.com/spf13/cobra"
)

type generationOptions struct {
	inputOnlyOptions
	preserveExisting bool
}

func (options *generationOptions) addFlags(command *cobra.Command) {
	options.addFlag(command)
	command.Flags().BoolVar(&options.preserveExisting, "preserve-existing", false, "Preserve source-specific settings, folders, ownership, and app start state when adopting an existing resource")
}

func (options *generationOptions) complete(group string, value dyn.Value) (dyn.Value, error) {
	if !options.preserveExisting {
		var err error
		value, err = generate.PortableResourceValue(group, value)
		if err != nil {
			return dyn.InvalidValue, err
		}
	}
	return generate.CompleteResourceValue(group, value, options.value)
}
