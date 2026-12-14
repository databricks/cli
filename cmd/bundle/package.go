package bundle

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/databricks/cli/bundle"
	bundleenv "github.com/databricks/cli/bundle/env"
	"github.com/databricks/cli/bundle/packaging"
	"github.com/databricks/cli/bundle/phases"
	"github.com/databricks/cli/cmd/bundle/utils"
	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdio"
	envlib "github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/spf13/cobra"
)

func newPackageCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "package",
		Short: "Build or deploy a self-contained bundle package",
		Long: `Build or deploy a self-contained bundle package.

` + "`bundle package build`" + ` writes a .dab archive of the bundle and the
PyPI and Maven dependencies it declares. ` + "`bundle package deploy`" + `
deploys that archive. Vendored dependencies are uploaded with the bundle
instead of being resolved from a repository at runtime.

The archive is built from the configuration as written, including dependencies
declared in every target, so the same file can be deployed to more than one
workspace.`,
	}
	cmd.AddCommand(newPackageBuildCommand())
	cmd.AddCommand(newPackageDeployCommand())
	return cmd
}

func newPackageBuildCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "build",
		Short: "Build a self-contained .dab archive",
		Long: `Build a self-contained .dab archive of this bundle.

The file is named <name>-<version>.dab. The version is bundle.version, or the
value of --version when that flag is set. PyPI packages, requirements files,
and Maven coordinates declared on jobs, clusters, pipelines, and environments
are downloaded into the archive. pip and mvn honor the index and repository
configuration already on this machine, including a private index such as
Artifactory or Nexus.

The archive does not contact a workspace. Deploy it with "bundle package deploy".`,
		Args: root.NoArgs,
	}

	var version string
	var output string
	cmd.Flags().StringVar(&version, "version", "", "Version to record in the archive. Defaults to bundle.version.")
	cmd.Flags().StringVar(&output, "file", "", "Write the archive to this path instead of <name>-<version>.dab in the working directory.")

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		ctx := logdiag.InitContext(cmd.Context())
		cmd.SetContext(ctx)

		b := bundle.MustLoad(ctx)
		if b == nil || logdiag.HasError(ctx) {
			return root.ErrAlreadyPrinted
		}
		// Load every target but do not select one. Dependencies that exist only
		// on a target still have to be in the archive, because the archive is
		// deployed to whichever target the user picks later.
		phases.Load(ctx, b)
		if logdiag.HasError(ctx) {
			return root.ErrAlreadyPrinted
		}

		out, err := packaging.Build(ctx, b, packaging.Options{
			Version: version,
			Output:  output,
		})
		if logdiag.HasError(ctx) {
			return root.ErrAlreadyPrinted
		}
		if err != nil {
			logdiag.LogError(ctx, err)
			return root.ErrAlreadyPrinted
		}

		display := out
		if cwd, cwdErr := os.Getwd(); cwdErr == nil {
			if rel, relErr := filepath.Rel(cwd, out); relErr == nil && filepath.IsLocal(rel) {
				display = rel
			}
		}
		cmdio.LogString(ctx, "Wrote "+filepath.ToSlash(display))
		return nil
	}

	return cmd
}

func newPackageDeployCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "deploy PACKAGE",
		Short: "Deploy a .dab archive",
		Long: `Deploy a .dab archive produced by "bundle package build".

The archive is unpacked and deployed to the selected target. PyPI packages,
requirements files, and Maven coordinates recorded in the archive are uploaded
with the bundle. Job, cluster, and environment dependencies are rewritten to
those files, so the cluster does not resolve them from a repository.`,
		Args: cobra.ExactArgs(1),
	}

	var force bool
	var forceLock bool
	var failOnActiveRuns bool
	var clusterId string
	var autoApprove bool
	var quiet int
	var selectResources []string
	cmd.Flags().BoolVar(&force, "force", false, "Force-override Git branch validation.")
	cmd.Flags().BoolVar(&forceLock, "force-lock", false, "Force acquisition of deployment lock.")
	cmd.Flags().BoolVar(&failOnActiveRuns, "fail-on-active-runs", false, "Fail if there are running jobs or pipelines in the deployment.")
	cmd.Flags().StringVarP(&clusterId, "cluster-id", "c", "", "Override cluster in the deployment with the given cluster ID.")
	cmd.Flags().BoolVar(&autoApprove, "auto-approve", false, "Skip interactive approvals that might be required for deployment.")
	cmd.Flags().CountVarP(&quiet, "quiet", "q", "Reduce output: -q prints only the summary, -qq prints only warnings and errors.")
	cmd.Flags().StringSliceVar(&selectResources, "select", nil, "Deploy only the specified resource (e.g. 'my_job' or 'jobs.my_job') or the resources matching a pattern (e.g. 'jobs.*' or 'etl_*'). Can be repeated or comma-separated.")

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		ctx := logdiag.InitContext(cmd.Context())
		cmd.SetContext(ctx)

		pkg, err := filepath.Abs(args[0])
		if err != nil {
			logdiag.LogError(ctx, err)
			return root.ErrAlreadyPrinted
		}
		dest, err := os.MkdirTemp("", "dab-deploy-*")
		if err != nil {
			logdiag.LogError(ctx, err)
			return root.ErrAlreadyPrinted
		}
		defer os.RemoveAll(dest)

		if err := packaging.Extract(pkg, dest); err != nil {
			logdiag.LogError(ctx, err)
			return root.ErrAlreadyPrinted
		}

		// The unpacked archive is the bundle root. The working directory stays
		// where the user ran the command.
		cmd.SetContext(envlib.Set(cmd.Context(), bundleenv.RootVariable, dest))

		_, err = utils.ProcessBundle(cmd, utils.ProcessOptions{
			// The context above already carries diagnostics, and the bundle root.
			SkipInitContext: true,
			InitFunc: func(b *bundle.Bundle) {
				b.Config.Bundle.Force = force
				utils.SetForceLock(cmd, b, forceLock)
				b.AutoApprove = autoApprove
				b.Select = selectResources
				b.Quiet = bundle.QuietLevel(quiet)
				if cmd.Flag("cluster-id").Changed {
					b.Config.Bundle.ClusterId = clusterId
				}
				if cmd.Flag("fail-on-active-runs").Changed {
					b.Config.Bundle.Deployment.FailOnActiveRuns = new(failOnActiveRuns)
				}
			},
			PostInitFunc: func(ctx context.Context, b *bundle.Bundle) error {
				if err := packaging.Apply(b); err != nil {
					return fmt.Errorf("applying package %s: %w", args[0], err)
				}
				return nil
			},
			AlwaysPull: true,
			Deploy:     true,
		})
		return err
	}

	return cmd
}
