package generate

import (
	"context"

	"github.com/databricks/cli/bundle/generate"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/logdiag"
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

func (options *generationOptions) complete(ctx context.Context, group string, value dyn.Value) (dyn.Value, error) {
	if !options.preserveExisting {
		var err error
		value, err = generate.PortableResourceValue(group, value)
		if err != nil {
			return dyn.InvalidValue, err
		}
		if group == "apps" && options.value.MustMap().Len() == 0 && len(generate.MissingAppEnvInputs(value)) > 0 {
			value, err = dyn.Walk(value, func(path dyn.Path, current dyn.Value) (dyn.Value, error) {
				if len(path) == 1 && path[0].Key() == "config" {
					return dyn.InvalidValue, dyn.ErrDrop
				}
				return current, nil
			})
			if err != nil {
				return dyn.InvalidValue, err
			}
			logdiag.LogDiag(ctx, diag.Warningf("Omitting incomplete inline app config because the Apps read API does not return config.env values. Keep those settings in app.yml or supply their actual values with --input-only-fields. Use --preserve-existing to require a complete export.")[0])
		}
	}
	return generate.CompleteResourceValue(group, value, options.value)
}
