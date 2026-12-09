package aircmd

import (
	"errors"
	"fmt"
	"io"
	"runtime"

	"github.com/databricks/cli/cmd/aitools"
	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/shellquote"
	"github.com/spf13/cobra"
)

// skillInstallArgs are the aitools install flags of skillInstallCommand.
var skillInstallArgs = []string{"--skills-only", "--skills", "databricks-ai-runtime"}

// installAIRuntimeSkill runs the skill installer. Tests replace it so they
// neither detect the host's coding agents nor fetch skills.
var installAIRuntimeSkill = runSkillInstaller

func newInitCommand() *cobra.Command {
	var recipe string
	cmd := &cobra.Command{
		Use:   "init",
		Args:  root.NoArgs,
		Short: "Set up AI Runtime and optionally download a cookbook recipe",
		Long: `Install the databricks-ai-runtime skill for coding agents. With --recipe, also
download that recipe from the AI Runtime Cookbook into the current directory
and print a command to run it.`,
		Example: `  databricks air init
  databricks air init --recipe sft-qwen3.8-27b-fsdp2-b300 -p my-profile`,
	}
	cmd.Flags().StringVar(&recipe, "recipe", "", "Name or cookbook-relative path of a recipe to download")

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		if outputIsJSON(cmd) {
			return errors.New("--output json is not supported by databricks air init")
		}
		withRecipe := cmd.Flags().Changed("recipe")
		if withRecipe && recipe == "" {
			return errors.New("--recipe must not be empty")
		}

		// Everything that can fail about the recipe fails before the installer
		// runs, so a failed init leaves neither skills nor a partial recipe.
		var pending *pendingRecipe
		if withRecipe {
			if !isSafeCookbookPath(recipe) {
				return fmt.Errorf("invalid recipe %q: use a recipe name or cookbook-relative path", recipe)
			}
			var err error
			pending, err = prepareRecipe(cmd, recipe, ".")
			if err != nil {
				return err
			}
		}

		if err := installAIRuntimeSkill(cmd); err != nil {
			return err
		}

		if pending != nil {
			if err := pending.write(); err != nil {
				return err
			}
		}

		printInitSummary(cmd.OutOrStdout(), pending, profileFlag(cmd))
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
	if err := checkRecipeDestination(destRoot, dir); err != nil {
		return nil, err
	}
	support, err := archive.recipeSupportPaths(recipe, dir)
	if err != nil {
		return nil, err
	}
	unchanged, err := checkSupportDestinations(destRoot, archive, support)
	if err != nil {
		return nil, err
	}
	return &pendingRecipe{
		archive:   archive,
		name:      recipe,
		dir:       dir,
		support:   support,
		unchanged: unchanged,
		destRoot:  destRoot,
	}, nil
}

// runSkillInstaller runs `databricks aitools install` for the
// databricks-ai-runtime skill on a detached command, as the legacy `skills
// install` alias does, so the installer keeps its own pre-run, prompts and
// errors.
func runSkillInstaller(cmd *cobra.Command) error {
	installCmd := aitools.NewInstallCmd()
	installCmd.SetContext(cmd.Context())
	installCmd.SetIn(cmd.InOrStdin())
	installCmd.SetOut(cmd.OutOrStdout())
	installCmd.SetErr(cmd.ErrOrStderr())
	// Root prints the returned error; the detached command must not print it,
	// or its usage, a second time.
	installCmd.SilenceErrors = true
	installCmd.SilenceUsage = true
	installCmd.SetArgs(skillInstallArgs)
	err := installCmd.Execute()
	// Root uploads telemetry from this command's context, so carry over the
	// auth config the install resolved on its own context.
	cmd.SetContext(installCmd.Context())
	return err
}

// outputIsJSON reports whether --output json was requested, also through
// DATABRICKS_OUTPUT_FORMAT, which sets the flag's default.
func outputIsJSON(cmd *cobra.Command) bool {
	f := cmd.Flag("output")
	if f == nil {
		return false
	}
	out, ok := f.Value.(*flags.Output)
	return ok && *out == flags.OutputJSON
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

func printInitSummary(w io.Writer, recipe *pendingRecipe, profile *string) {
	fmt.Fprintln(w, "Welcome to AI Runtime!")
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
