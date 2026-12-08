package generate

import (
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/bundle/generate"
	"github.com/databricks/cli/cmd/bundle/deployment"
	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/atomicfile"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/jsonloader"
	"github.com/databricks/cli/libs/dyn/yamlsaver"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/cli/libs/textutil"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

type generator struct {
	newCommand func() *cobra.Command
	idFlag     string
}

var generators = map[string]generator{
	"alerts":       {newCommand: NewGenerateAlertCommand},
	"apps":         {newCommand: NewGenerateAppCommand, idFlag: "existing-app-name"},
	"dashboards":   {newCommand: NewGenerateDashboardCommand},
	"genie_spaces": {newCommand: NewGenerateGenieSpaceCommand},
	"jobs":         {newCommand: NewGenerateJobCommand, idFlag: "existing-job-id"},
	"pipelines":    {newCommand: NewGeneratePipelineCommand, idFlag: "existing-pipeline-id"},
}

func NewCommands() []*cobra.Command {
	descriptions := config.SupportedResources()
	var commands []*cobra.Command
	for _, group := range slices.Sorted(maps.Keys(dresources.SupportedResources)) {
		if group == "job_runs" || group == "internal_immutable_snapshots" || strings.Contains(group, ".") {
			continue
		}
		var command *cobra.Command
		if specialized, ok := generators[group]; ok {
			command = specialized.newCommand()
			if specialized.idFlag != "" {
				aliasIDFlag(command, specialized.idFlag)
			}
		} else {
			command = newResourceCommand(group, descriptions[group])
		}
		command.Aliases = append(command.Aliases, group)
		commands = append(commands, command)
	}
	return commands
}

func aliasIDFlag(command *cobra.Command, name string) {
	command.Flags().SetNormalizeFunc(func(_ *pflag.FlagSet, flag string) pflag.NormalizedName {
		if flag == "existing-id" {
			return pflag.NormalizedName(name)
		}
		return pflag.NormalizedName(flag)
	})
}

func newResourceCommand(group string, description resources.ResourceDescription) *cobra.Command {
	var existingID string
	var configDir string
	var force bool
	var bind bool
	var inputOnlyFields flags.JsonFlag

	name := strings.ReplaceAll(description.SingularName, "_", "-")
	title := strings.ToLower(description.SingularTitle)
	command := &cobra.Command{
		Use:   name,
		Short: "Generate bundle configuration for " + title,
		Long: fmt.Sprintf(`Generate bundle configuration for an existing %s.

Read the resource from the workspace and write its bundle configuration to
<config-dir>/<key>.%s.yml. Use the same identifier as
"databricks bundle deployment bind" for --existing-id.

Some APIs do not return write-only configuration. Supply actual values for these
fields with --input-only-fields '{"field.path": value}' or @file.json. Only
fields classified as input-only are accepted; readable fields cannot be replaced.

Example:
  databricks bundle generate %s --existing-id ID --key my_%s`, title, description.SingularName, name, description.SingularName),
		Args: root.ExactArgs(0),
	}
	command.Flags().StringVar(&existingID, "existing-id", "", "ID of the "+title+" to generate configuration for")
	command.MarkFlagRequired("existing-id")
	command.Flags().StringVarP(&configDir, "config-dir", "d", "resources", "Directory path where the output bundle config will be stored")
	command.Flags().BoolVarP(&force, "force", "f", false, "Force overwrite existing files in the output directory")
	command.Flags().BoolVarP(&bind, "bind", "b", false, "automatically bind the generated resource to the existing resource")
	command.Flags().MarkHidden("bind")
	command.Flags().Var(&inputOnlyFields, "input-only-fields", "JSON object mapping input-only field paths to actual values (inline or @file.json)")

	command.RunE = func(command *cobra.Command, _ []string) error {
		if existingID == "" {
			return errors.New("--existing-id must not be empty")
		}
		inputOnlyFields.SetStdin(command.InOrStdin())
		raw, err := inputOnlyFields.Raw()
		if err != nil {
			return err
		}
		inputs := dyn.V(map[string]dyn.Value{})
		if raw != nil {
			inputs, err = jsonloader.LoadJSON(raw, inputOnlyFields.Source())
			if err != nil {
				return err
			}
		}
		ctx := logdiag.InitContext(command.Context())
		command.SetContext(ctx)
		bundle := root.MustConfigureBundle(command)
		if bundle == nil || logdiag.HasError(ctx) {
			return root.ErrAlreadyPrinted
		}

		value, resourceName, err := generate.ReadResource(ctx, bundle.WorkspaceClient(ctx), group, existingID)
		if err != nil {
			return err
		}
		key := command.Flag("key").Value.String()
		if key == "" {
			key = textutil.NormalizeString(resourceName)
		}
		if key == "" {
			return fmt.Errorf("cannot derive a resource key for %s %q; specify --key", description.SingularName, existingID)
		}
		if strings.ContainsAny(key, `./\[]`) {
			return fmt.Errorf("--key %q must not contain path separators, dots, or brackets", key)
		}
		value, err = generate.CompleteResourceValue(group, value, inputs)
		if err != nil {
			return err
		}
		var secretFile *secretValueFile
		variables := dyn.InvalidValue
		if group == "secrets" {
			value, variables, secretFile, err = prepareSecretValue(bundle.BundleRootPath, bundle.Config.Bundle.Target, key, value)
			if err != nil {
				return err
			}
		}

		filename := filepath.Join(configDir, key+"."+description.SingularName+".yml")
		result := dyn.NewMapping()
		result.SetLoc("resources", nil, dyn.V(map[string]dyn.Value{
			group: dyn.V(map[string]dyn.Value{key: value}),
		}))
		if variables.IsValid() {
			result.SetLoc("variables", nil, variables)
		}
		err = yamlsaver.NewPrivateSaver().SaveAsYAML(result, filename, force)
		if err != nil {
			return err
		}
		if secretFile != nil {
			if _, err := bundle.LocalStateDir(ctx); err != nil {
				return err
			}
			if err := atomicfile.Write(secretFile.path, secretFile.data, 0o600, atomicfile.MkDir(0o700)); err != nil {
				return err
			}
			cmdio.LogString(ctx, "Secret value saved to local variable overrides "+filepath.ToSlash(secretFile.path)+"; do not commit this file")
		}
		cmdio.LogString(ctx, description.SingularTitle+" configuration successfully saved to "+filepath.ToSlash(filename))
		warnIfNotIncluded(ctx, bundle, filename)
		if bind {
			return deployment.BindResource(command, group+"."+key, existingID, true, false, true)
		}
		return nil
	}
	return command
}
