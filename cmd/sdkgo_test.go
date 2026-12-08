package cmd

import (
	"io"
	"maps"
	"reflect"
	"slices"
	"testing"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/sdkgo"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// commandSurface is what a user of a command sees of it without running it.
type commandSurface struct {
	Use, Short, Long, Example, GroupID string
	Aliases, SuggestFor, ValidArgs     []string
	Hidden, HasValidArgsFunction       bool
	Annotations                        map[string]string
	HasArgs                            bool
	// ArgsErrors holds the error of the Args check on zero, one and two arguments.
	ArgsErrors             []string
	Usage                  string
	Flags, PersistentFlags []flagSurface
}

type flagSurface struct {
	Name, Shorthand, Type, Usage, DefValue, NoOptDefVal, Deprecated string
	Hidden                                                          bool
	Annotations                                                     map[string][]string
}

// buildCommands builds every command with sdk as DATABRICKS_CLI_GO_SDK, and returns
// them keyed by their path.
func buildCommands(t *testing.T, sdk string) map[string]*cobra.Command {
	ctx := env.Set(t.Context(), sdkgo.EnvVar, sdk)
	commands := map[string]*cobra.Command{}
	var walk func(cmd *cobra.Command)
	walk = func(cmd *cobra.Command) {
		commands[cmd.CommandPath()] = cmd
		for _, sub := range cmd.Commands() {
			walk(sub)
		}
	}
	for _, spec := range topLevelSpecs() {
		walk(root.NewCommand(ctx, spec))
	}
	return commands
}

func surfaceOf(cmd *cobra.Command) commandSurface {
	s := commandSurface{
		Use:                  cmd.Use,
		Short:                cmd.Short,
		Long:                 cmd.Long,
		Example:              cmd.Example,
		GroupID:              cmd.GroupID,
		Aliases:              cmd.Aliases,
		SuggestFor:           cmd.SuggestFor,
		ValidArgs:            cmd.ValidArgs,
		Hidden:               cmd.Hidden,
		HasValidArgsFunction: cmd.ValidArgsFunction != nil,
		Annotations:          cmd.Annotations,
		HasArgs:              cmd.Args != nil,
		Usage:                cmd.UsageString(),
		Flags:                flagSurfaces(cmd.Flags()),
		PersistentFlags:      flagSurfaces(cmd.PersistentFlags()),
	}
	for _, args := range [][]string{{}, {"a"}, {"a", "b"}} {
		s.ArgsErrors = append(s.ArgsErrors, errorText(cmd.ValidateArgs(args)))
	}
	return s
}

func flagSurfaces(flags *pflag.FlagSet) []flagSurface {
	var surfaces []flagSurface
	flags.VisitAll(func(f *pflag.Flag) {
		surfaces = append(surfaces, flagSurface{
			Name:        f.Name,
			Shorthand:   f.Shorthand,
			Type:        f.Value.Type(),
			Usage:       f.Usage,
			DefValue:    f.DefValue,
			NoOptDefVal: f.NoOptDefVal,
			Deprecated:  f.Deprecated,
			Hidden:      f.Hidden,
			Annotations: f.Annotations,
		})
	})
	return surfaces
}

// preRunError runs the PreRunE of cmd as cobra does once it parsed the flags, and
// returns the text of its error.
func preRunError(t *testing.T, cmd *cobra.Command) string {
	testIO := cmdio.NewTestIOWith(nil, io.Discard, io.Discard, cmdio.TestOptions{})
	ctx := cmdio.InContext(t.Context(), testIO)
	// A bundle found above the working directory would configure the client.
	cmd.SetContext(root.SkipLoadBundle(ctx))
	return errorText(cmd.PreRunE(cmd, nil))
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// TestModularCommandsMatchLegacy checks that the constructor of each command on the
// modular Go SDK gives it the surface, the Args check and the PreRunE of its legacy
// constructor, and that these commands are the only ones that
// DATABRICKS_CLI_GO_SDK=modular builds differently.
func TestModularCommandsMatchLegacy(t *testing.T) {
	// PreRunE resolves credentials from the process environment, which must hold none,
	// so that it fails the same way on every machine.
	testutil.CleanupEnvironment(t)

	legacy := buildCommands(t, "legacy")
	modular := buildCommands(t, "modular")
	require.ElementsMatch(t, slices.Collect(maps.Keys(legacy)), slices.Collect(maps.Keys(modular)))

	var built []string
	for path, cmd := range legacy {
		assert.Equal(t, surfaceOf(cmd), surfaceOf(modular[path]), path)
		// Each constructor's RunE is its own function literal.
		legacyRunE := reflect.ValueOf(cmd.RunE).Pointer()
		modularRunE := reflect.ValueOf(modular[path].RunE).Pointer()
		if legacyRunE != modularRunE {
			built = append(built, path)
			assert.Equal(t, preRunError(t, cmd), preRunError(t, modular[path]), path)
		}
	}
	assert.ElementsMatch(t, []string{
		"cluster-policies create",
		"cluster-policies delete",
		"cluster-policies edit",
		"cluster-policies get",
		"cluster-policies list",
	}, built)
}
