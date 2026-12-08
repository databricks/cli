package cmd

import (
	"maps"
	"reflect"
	"slices"
	"testing"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/sdkgo"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// commandSurface is what a user of a command sees of it without running it.
type commandSurface struct {
	Use, Short, Long string
	Hidden           bool
	Annotations      map[string]string
	HasArgs          bool
	Usage            string
	Flags            []flagSurface
}

type flagSurface struct {
	Name, Shorthand, Type, Usage, DefValue, NoOptDefVal, Deprecated string
	Hidden                                                          bool
}

// buildCommands builds every command with sdk as DATABRICKS_CLI_GO_SDK, and returns
// each command's surface and the code pointer of its RunE, keyed by its path.
func buildCommands(t *testing.T, sdk string) (map[string]commandSurface, map[string]uintptr) {
	ctx := env.Set(t.Context(), sdkgo.EnvVar, sdk)
	surfaces := map[string]commandSurface{}
	runE := map[string]uintptr{}
	var walk func(cmd *cobra.Command)
	walk = func(cmd *cobra.Command) {
		s := commandSurface{
			Use:         cmd.Use,
			Short:       cmd.Short,
			Long:        cmd.Long,
			Hidden:      cmd.Hidden,
			Annotations: cmd.Annotations,
			HasArgs:     cmd.Args != nil,
			Usage:       cmd.UsageString(),
		}
		cmd.Flags().VisitAll(func(f *pflag.Flag) {
			s.Flags = append(s.Flags, flagSurface{
				Name:        f.Name,
				Shorthand:   f.Shorthand,
				Type:        f.Value.Type(),
				Usage:       f.Usage,
				DefValue:    f.DefValue,
				NoOptDefVal: f.NoOptDefVal,
				Deprecated:  f.Deprecated,
				Hidden:      f.Hidden,
			})
		})
		surfaces[cmd.CommandPath()] = s
		// Each constructor's RunE is its own function literal.
		runE[cmd.CommandPath()] = reflect.ValueOf(cmd.RunE).Pointer()
		for _, sub := range cmd.Commands() {
			walk(sub)
		}
	}
	for _, spec := range topLevelSpecs() {
		walk(root.NewCommand(ctx, spec))
	}
	return surfaces, runE
}

// TestModularCommandsMatchLegacy checks that the constructor of each command on the
// modular Go SDK gives it the flags and help of its legacy constructor, and that these
// commands are the only ones that DATABRICKS_CLI_GO_SDK=modular builds differently.
func TestModularCommandsMatchLegacy(t *testing.T) {
	legacy, legacyRunE := buildCommands(t, "legacy")
	modular, modularRunE := buildCommands(t, "modular")
	require.ElementsMatch(t, slices.Collect(maps.Keys(legacy)), slices.Collect(maps.Keys(modular)))

	var built []string
	for path, surface := range legacy {
		assert.Equal(t, surface, modular[path], path)
		if legacyRunE[path] != modularRunE[path] {
			built = append(built, path)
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
