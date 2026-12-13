package bundle

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/env"
	"github.com/databricks/cli/bundle/resources"
	"github.com/databricks/cli/bundle/run"
	"github.com/databricks/cli/bundle/run/output"
	"github.com/databricks/cli/bundle/statemgmt"
	"github.com/databricks/cli/cmd/bundle/utils"
	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/execv"
	"github.com/databricks/cli/libs/fakeworkspace"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/spf13/cobra"
)

func promptRunArgument(ctx context.Context, b *bundle.Bundle) (string, error) {
	var scripts []cmdio.Tuple
	for k := range b.Config.Scripts {
		scripts = append(scripts, cmdio.Tuple{Name: "Script: " + k, Id: k})
	}
	return utils.PromptResource(ctx, b, "Resource to run", scripts, run.IsRunnable)
}

// resolveRunArgument resolves the resource key to run.
// It returns the remaining arguments to pass to the runner, if applicable.
func resolveRunArgument(ctx context.Context, b *bundle.Bundle, args []string) (string, []string, error) {
	// If no arguments are specified, prompt the user to select something to run.
	if len(args) == 0 && cmdio.IsPromptSupported(ctx) {
		key, err := promptRunArgument(ctx, b)
		if err != nil {
			return "", nil, err
		}
		return key, args, nil
	}

	if len(args) < 1 {
		return "", nil, errors.New("expected a KEY of the resource to run")
	}

	return args[0], args[1:], nil
}

func keyToRunner(b *bundle.Bundle, arg string) (run.Runner, error) {
	// Locate the resource to run.
	ref, err := resources.Lookup(b, arg, run.IsRunnable)
	if err != nil {
		return nil, err
	}

	// Convert the resource to a runnable resource.
	runner, err := run.ToRunner(b, ref)
	if err != nil {
		return nil, err
	}

	return runner, nil
}

func newRunCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "run [flags] [KEY]",
		Short: "Run a job, pipeline update or app",
		Long: `Run the job, pipeline or app identified by KEY.

The KEY is the unique identifier of the resource to run. In addition to
customizing the run using any of the available flags, you can also specify
keyword or positional arguments as shown in these examples:

   databricks bundle run my_job -- --key1 value1 --key2 value2

Or:

   databricks bundle run my_job -- value1 value2 value3

If the specified job uses job parameters or the job has a notebook task with
parameters, the first example applies and flag names are mapped to the
parameter names.

If the specified job does not use job parameters and the job has a Python file
task or a Python wheel task, the second example applies.

` + run.PipelineRefreshHelp + `

---------------------------------------------------------

You can also use the bundle run command to execute scripts / commands in the same
authentication context as the bundle.

Authentication to the input command will be provided by setting the appropriate
environment variables that Databricks tools use to authenticate.

Example usage:
1. databricks bundle run -- echo "hello, world"
2. databricks bundle run -- /bin/bash -c "echo hello"
3. databricks bundle run -- uv run pytest

---------------------------------------------------------
`,
	}

	var runOptions run.Options
	runOptions.Define(cmd)

	var noWait bool
	var restart bool
	cmd.Flags().BoolVar(&noWait, "no-wait", false, "Don't wait for the run to complete.")
	cmd.Flags().BoolVar(&restart, "restart", false, "Restart the run if it is already running.")

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		// Inline execution (databricks bundle run -- <command>) doesn't need Initialize or state.
		if cmd.ArgsLenAtDash() == 0 && len(args) > 0 {
			b, err := utils.ProcessBundle(cmd, utils.ProcessOptions{
				SkipInitialize: true,
				InitFunc: func(b *bundle.Bundle) {
					b.AllowTerraformEngineConfig = true
				},
			})
			if err != nil {
				return err
			}
			return executeInline(cmd, args, b)
		}

		// Non-inline: use ProcessBundleRet for full lifecycle including state management.
		// PostInitFunc resolves the argument and handles scripts (no state needed).
		// PostStateFunc handles resource runs (state already opened by process.go).
		var key string
		var runArgs []string

		_, _, err := utils.ProcessBundleRet(cmd, utils.ProcessOptions{
			AlwaysPull:        true,
			ErrorOnEmptyState: true,
			// Let users run a bundle that pins the removed Terraform engine.
			InitFunc: func(b *bundle.Bundle) {
				b.AllowTerraformEngineConfig = true
			},
			PostInitFunc: func(ctx context.Context, b *bundle.Bundle) error {
				var err error
				key, runArgs, err = resolveRunArgument(ctx, b, args)
				if err != nil {
					return err
				}

				// Script path: execute immediately (no state needed).
				// executeScript replaces the process on success or returns error.
				if _, ok := b.Config.Scripts[key]; ok {
					if len(runArgs) > 0 {
						return fmt.Errorf("additional arguments are not supported for scripts. Got: %v. We recommend using environment variables to pass runtime arguments to a script. For example: FOO=bar databricks bundle run my_script", runArgs)
					}
					return executeScript(b.Config.Scripts[key], cmd, b)
				}

				return nil
			},
			EmptyStateFunc: func(ctx context.Context, b *bundle.Bundle) error {
				_, err := resources.Lookup(b, key, run.IsRunnable)
				return err
			},
			PostStateFunc: func(ctx context.Context, b *bundle.Bundle, stateDesc *statemgmt.StateDesc) error {
				ref, err := resources.Lookup(b, key, run.IsRunnable)
				if err != nil {
					return err
				}

				// Resolve ${resources.*} references within the resource being run so its
				// runner sees concrete values (e.g. an app's env vars referencing another
				// resource, or its source_code_path pointing at the immutable snapshot's
				// full_path, which lives only in the deployed state).
				target := dyn.NewPath(dyn.Key("resources"), dyn.Key(ref.Description.PluralName), dyn.Key(ref.Key))
				if err := b.DeploymentBundle.ResolveConfigAgainstState(&b.Config, target); err != nil {
					return err
				}

				// Re-resolve after ResolveConfigAgainstState so the runner reads the resolved
				// resource; the ref above is a pre-resolution snapshot.
				runner, err := keyToRunner(b, key)
				if err != nil {
					return err
				}

				err = runner.ParseArgs(runArgs, &runOptions)
				if err != nil {
					return err
				}

				if ref.Description.SingularName == "pipeline" {
					if err := runOptions.Pipeline.ResolveRefreshSelectors(ctx, b); err != nil {
						return err
					}
				}

				runOptions.NoWait = noWait
				if fakeworkspace.GetMode(ctx).Enabled {
					// The fake reports runs as finished, so the output would otherwise read as if
					// code ran. Written to stderr like the fake's own line, whatever the log level.
					cmdio.LogString(ctx, "Warn: Fake workspace mode: the fake finishes runs without running any code, so the status and output below are made up.")
				}
				var runOutput output.RunOutput
				if restart {
					runOutput, err = runner.Restart(ctx, &runOptions)
				} else {
					runOutput, err = runner.Run(ctx, &runOptions)
				}
				if err != nil {
					return err
				}

				if runOutput != nil {
					switch root.OutputType(cmd) {
					case flags.OutputText:
						resultString, err := runOutput.String()
						if err != nil {
							return err
						}
						_, err = cmd.OutOrStdout().Write([]byte(resultString))
						if err != nil {
							return err
						}
					case flags.OutputJSON:
						b, err := json.MarshalIndent(runOutput, "", "  ")
						if err != nil {
							return err
						}
						_, err = cmd.OutOrStdout().Write(b)
						if err != nil {
							return err
						}
						_, _ = cmd.OutOrStdout().Write([]byte{'\n'})
					default:
						return fmt.Errorf("unknown output type %s", root.OutputType(cmd))
					}
				}
				return nil
			},
		})
		return err
	}

	cmd.ValidArgsFunction = func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		ctx := logdiag.InitContext(cmd.Context())
		cmd.SetContext(ctx)

		b := root.MustConfigureBundle(cmd)
		if logdiag.HasError(cmd.Context()) {
			return nil, cobra.ShellCompDirectiveError
		}

		// No completion in the context of a bundle.
		// Source and destination paths are taken from bundle configuration.
		if b == nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}

		if len(args) == 0 {
			completions := resources.Completions(b, run.IsRunnable)
			return slices.Collect(maps.Keys(completions)), cobra.ShellCompDirectiveNoFileComp
		} else {
			// If we know the resource to run, we can complete additional positional arguments.
			runner, err := keyToRunner(b, args[0])
			if err != nil {
				return nil, cobra.ShellCompDirectiveError
			}
			return runner.CompleteArgs(args[1:], toComplete)
		}
	}

	return cmd
}

func scriptEnv(cmd *cobra.Command, b *bundle.Bundle) []string {
	// In fake workspace mode the child gets no credential and no profile, and a CLI it starts
	// finds the fake through the environment.
	if childEnv := b.ChildProcessEnv(cmd.Context()); childEnv != nil {
		if b.Config.Bundle.Target != "" {
			childEnv = append(childEnv, env.TargetVariable+"="+b.Config.Bundle.Target)
		}
		return childEnv
	}

	out := auth.ProcessEnv(cmdctx.ConfigUsed(cmd.Context()))

	// If user has specified a target, pass it to the child command.
	//
	// This is only useful for when the Databricks CLI is the child command.
	if b.Config.Bundle.Target != "" {
		out = append(out, env.TargetVariable+"="+b.Config.Bundle.Target)
	}

	// If the bundle has a profile configured, explicitly pass it to the child command.
	//
	// This is only useful for when the Databricks CLI is the child command,
	// since if we do not explicitly pass the profile, the CLI will use the
	// auth configured in the bundle YAML configuration (if any).
	if b.Config.Workspace.Profile != "" {
		out = append(out, "DATABRICKS_CONFIG_PROFILE="+b.Config.Workspace.Profile)
	}

	return out
}

func executeScript(script config.Script, cmd *cobra.Command, b *bundle.Bundle) error {
	env := scriptEnv(cmd, b)
	// Append after the auth/target variables so a script's env: section takes
	// precedence on collision (os/exec uses the last value for a duplicate key).
	for _, name := range slices.Sorted(maps.Keys(script.Env)) {
		env = append(env, name+"="+script.Env[name])
	}
	// In fake workspace mode the Databricks authentication variables win over the env: section
	// too, which can interpolate the real host or a credential into them.
	if fakeEnv := b.ChildProcessEnvFrom(cmd.Context(), env); fakeEnv != nil {
		env = fakeEnv
	}
	return execv.Shell(cmd.Context(), script.Content, b.BundleRootPath, env)
}

func executeInline(cmd *cobra.Command, args []string, b *bundle.Bundle) error {
	dir, err := os.Getwd()
	if err != nil {
		return err
	}

	return execv.Execv(cmd.Context(), execv.Options{
		Args: args,
		Env:  scriptEnv(cmd, b),
		Dir:  dir,
	})
}
