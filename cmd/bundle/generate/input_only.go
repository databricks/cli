package generate

import (
	"errors"

	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/jsonloader"
	"github.com/databricks/cli/libs/flags"
	"github.com/spf13/cobra"
)

type inputOnlyOptions struct {
	flag  flags.JsonFlag
	value dyn.Value
}

func (options *inputOnlyOptions) addFlag(command *cobra.Command) {
	command.Flags().Var(&options.flag, "input-only-fields", "JSON object mapping input-only field paths to actual values (inline or @file.json)")
	command.Flags().Lookup("input-only-fields").DefValue = ""
}

func (options *inputOnlyOptions) load(command *cobra.Command) error {
	options.flag.SetStdin(command.InOrStdin())
	raw, err := options.flag.Raw()
	if err != nil {
		return err
	}
	options.value = dyn.V(map[string]dyn.Value{})
	if raw == nil {
		return nil
	}
	options.value, err = jsonloader.LoadJSON(raw, options.flag.Source())
	if err != nil {
		return err
	}
	if options.value.Kind() != dyn.KindMap {
		return errors.New("--input-only-fields must be a JSON object mapping resource field paths to values")
	}
	return nil
}
