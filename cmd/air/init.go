package aircmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/agent"
	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/aitools/installer"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/shellquote"
	"github.com/databricks/cli/libs/skills"
	"github.com/spf13/cobra"
)

// aiRuntimeSkill is the skill that skillInstallCommand installs.
const aiRuntimeSkill = "databricks-ai-runtime"

func newInitCommand() *cobra.Command {
	var recipe string
	cmd := &cobra.Command{
		Use:   "init",
		Args:  root.NoArgs,
		Short: "Get started with AI Runtime and optionally download a cookbook recipe",
		Long: `Show how to install the databricks-ai-runtime skill for coding agents. With
--recipe, also download that recipe from the AI Runtime Cookbook into the
current directory and print a command to run it.`,
		Example: `  databricks air init
  databricks air init --recipe sft-qwen3.8-27b-fsdp2-b300 -p my-profile`,
	}
	cmd.Flags().StringVar(&recipe, "recipe", "", "Name or cookbook-relative path of a recipe to download")

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		if root.OutputType(cmd) == flags.OutputJSON {
			return errors.New("--output json is not supported by databricks air init")
		}
		withRecipe := cmd.Flags().Changed("recipe")
		if withRecipe && recipe == "" {
			return errors.New("--recipe must not be empty")
		}

		// The recipe is downloaded, resolved and checked before anything is
		// written. A failed write removes what it created.
		var pending *pendingRecipe
		if withRecipe {
			// A shell completes a directory name with a trailing slash.
			name := strings.TrimSuffix(recipe, "/")
			if !isSafeCookbookPath(name) {
				return fmt.Errorf("invalid recipe %q: use a recipe name or cookbook-relative path", recipe)
			}
			var err error
			pending, err = prepareRecipe(cmd, name, ".")
			if err != nil {
				return err
			}
			if err := pending.write(); err != nil {
				return err
			}
		}

		printInitSummary(cmd.OutOrStdout(), pending, profileFlag(cmd), showSkillInstall(cmd.Context()))
		return nil
	}
	return cmd
}

// prepareRecipe downloads the cookbook and checks that recipe resolves to a
// directory that can be written under destRoot, together with the files outside
// it that its code_source packages.
func prepareRecipe(cmd *cobra.Command, recipe, destRoot string) (*pendingRecipe, error) {
	ctx := cmd.Context()
	cmdio.LogString(ctx, fmt.Sprintf("Downloading recipe %q...", recipe))
	data, err := downloadCookbook(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to download the AI Runtime Cookbook: %w", err)
	}
	archive, err := readCookbookArchive(data)
	if err != nil {
		return nil, fmt.Errorf("failed to download the AI Runtime Cookbook: %w", err)
	}
	dir, err := archive.resolve(recipe)
	if err != nil {
		return nil, err
	}
	if err := archive.check(recipe, dir); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(destRoot)
	if err != nil {
		return nil, recipeWriteError(recipe, err)
	}
	defer root.Close()
	if err := checkRecipeDestination(root, recipe, dir); err != nil {
		return nil, err
	}
	support, err := archive.recipeSupportPaths(recipe, dir)
	if err != nil {
		return nil, err
	}
	unchanged, err := checkSupportDestinations(root, recipe, archive, support)
	if err != nil {
		return nil, err
	}
	pending := &pendingRecipe{
		archive:   archive,
		name:      recipe,
		dir:       dir,
		support:   support,
		unchanged: unchanged,
		destRoot:  destRoot,
	}
	if err := checkRecipeSize(pending); err != nil {
		return nil, err
	}
	return pending, nil
}

// showSkillInstall reports whether init shows how to install the skill. The
// switches that hide the skill install text in air help hide it here too.
func showSkillInstall(ctx context.Context) bool {
	if skills.AgentFeaturesDisabled(ctx) || agent.NotAnAgent(ctx) {
		return false
	}
	return !aiRuntimeSkillInstalled(ctx)
}

// aiRuntimeSkillInstalled reports whether the install state of the global
// scope, or of a project scope in the working directory, lists the
// databricks-ai-runtime skill or a Databricks plugin, which ships it. It only
// reads the state; an unreadable state counts as not installed, so init then
// shows how to install the skill.
func aiRuntimeSkillInstalled(ctx context.Context) bool {
	for _, dir := range []func(context.Context) (string, error){installer.GlobalSkillsDir, installer.ProjectSkillsDir} {
		path, err := dir(ctx)
		if err != nil {
			continue
		}
		state, err := installer.LoadState(path)
		if err != nil || state == nil {
			continue
		}
		if _, ok := state.Skills[aiRuntimeSkill]; ok {
			return true
		}
		for name, record := range state.Plugins {
			if a := agents.ByName(name); a != nil && a.Plugin != nil && record.Plugin == a.Plugin.ID {
				return true
			}
		}
	}
	return false
}

// profileFlag returns the --profile value when it was set on the command line.
// A profile from the environment or the default profile is not repeated in the
// printed command, so the command works the same way it would here.
func profileFlag(cmd *cobra.Command) *string {
	f := cmd.Flag("profile")
	if f == nil || !f.Changed {
		return nil
	}
	value := f.Value.String()
	return &value
}

func printInitSummary(w io.Writer, recipe *pendingRecipe, profile *string, showInstall bool) {
	fmt.Fprintln(w, "Welcome to AI Runtime!")
	if showInstall {
		fmt.Fprintln(w, "To let your coding agent use AI Runtime, install its skill:")
		fmt.Fprintln(w, "  "+skillInstallCommand)
	}
	fmt.Fprintln(w, "Explore the AI Runtime Cookbook for inspiration: "+cookbookRepoURL)
	if recipe == nil {
		return
	}
	fmt.Fprintln(w, "Recipe downloaded to "+recipe.dir)
	if command, ok := recipeRunCommand(runtime.GOOS, recipe.dir, profile); ok {
		fmt.Fprintln(w, "Run the recipe:")
		fmt.Fprintln(w, "  "+command)
	}
}

// recipeRunCommand renders the command that runs a downloaded recipe for the
// shell on goos. It reports false when a value cannot be quoted so that the
// shell passes it on unchanged; then no command is printed.
func recipeRunCommand(goos, dir string, profile *string) (string, bool) {
	file, ok := shellquote.Arg(goos, dir+"/workload.yaml")
	if !ok {
		return "", false
	}
	command := "databricks air run --file " + file
	if profile != nil {
		quoted, ok := shellquote.Arg(goos, *profile)
		if !ok {
			return "", false
		}
		command += " -p " + quoted
	}
	return command, true
}
