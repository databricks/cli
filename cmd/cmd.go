package cmd

import (
	"context"
	"strings"

	aircmd "github.com/databricks/cli/cmd/air"
	aitoolscmd "github.com/databricks/cli/cmd/aitools"
	"github.com/databricks/cli/cmd/psql"
	sandboxssh "github.com/databricks/cli/experimental/ssh/sandbox"
	ssh "github.com/databricks/cli/libs/ssh/cmd"
	"github.com/databricks/databricks-sdk-go"

	"github.com/databricks/cli/cmd/account"
	"github.com/databricks/cli/cmd/api"
	"github.com/databricks/cli/cmd/auth"
	"github.com/databricks/cli/cmd/bundle"
	"github.com/databricks/cli/cmd/cache"
	"github.com/databricks/cli/cmd/completion"
	"github.com/databricks/cli/cmd/configure"
	"github.com/databricks/cli/cmd/experimental"
	"github.com/databricks/cli/cmd/feedback"
	"github.com/databricks/cli/cmd/fs"
	"github.com/databricks/cli/cmd/labs"
	"github.com/databricks/cli/cmd/pipelines"
	"github.com/databricks/cli/cmd/quickstart"
	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/cmd/sandbox"
	"github.com/databricks/cli/cmd/selftest"
	skillscmd "github.com/databricks/cli/cmd/skills"
	"github.com/databricks/cli/cmd/sync"
	"github.com/databricks/cli/cmd/version"
	"github.com/databricks/cli/cmd/workspace"
	"github.com/databricks/cli/libs/cmdgroup"
	"github.com/databricks/cli/libs/skills"
	"github.com/spf13/cobra"
)

const (
	mainGroup        = "main"
	permissionsGroup = "permissions"
)

// withGroups returns spec with a Build that also groups the command's
// subcommands into groups, keeping only groups that have available commands.
func withGroups(spec root.CommandSpec, groups []cobra.Group) root.CommandSpec {
	build := spec.Build
	spec.Build = func(ctx context.Context, cmd *cobra.Command) {
		build(ctx, cmd)
		cmdgroup.Configure(cmd, groups)
	}
	return spec
}

// workspaceSpec returns spec with a Build that also groups the subcommands of
// a generated workspace command and orders its permissions subcommands last.
func workspaceSpec(spec root.CommandSpec) root.CommandSpec {
	build := spec.Build
	spec.Build = func(ctx context.Context, cmd *cobra.Command) {
		build(ctx, cmd)

		// Order the permissions subcommands after the main commands.
		for _, sub := range cmd.Commands() {
			// some commands override groups in overrides.go, leave them as-is
			if sub.GroupID != "" {
				continue
			}

			switch {
			case strings.HasSuffix(sub.Name(), "-permissions"), strings.HasSuffix(sub.Name(), "-permission-levels"):
				sub.GroupID = permissionsGroup
			default:
				sub.GroupID = mainGroup
			}
		}
	}
	return withGroups(spec, []cobra.Group{
		{ID: mainGroup, Title: "Main Commands"},
		{ID: pipelines.ManagementGroupID, Title: "Management Commands"},
		{ID: permissionsGroup, Title: "Permission Commands"},
	})
}

// New returns the CLI's command tree.
func New(ctx context.Context) *root.Tree {
	cli := root.NewTree(ctx)
	cli.Add(topLevelSpecs()...)
	if skills.Enabled(ctx) {
		cli.Add(skillscmd.Spec)
	}

	// Add workspace command groups, filtering out empty groups or groups with only hidden commands.
	cli.AddGroups(append(workspace.Groups(), cobra.Group{
		ID:    "development",
		Title: "Developer Tools",
	})...)

	return cli
}

// airSpec adds `air ssh`, whose SSH tunnel client lives in experimental/ssh.
func airSpec() root.CommandSpec {
	spec := aircmd.Spec
	spec.Build = func(ctx context.Context, cmd *cobra.Command) {
		aircmd.Spec.Build(ctx, cmd)
		cmd.AddCommand(aircmd.NewSSHCommand(aircmd.SSHTunnel{
			Check: func(ctx context.Context, w *databricks.WorkspaceClient, s aircmd.SSHServer) error {
				return ssh.CheckAttach(ctx, w, attachOptions(s))
			},
			Upload: func(ctx context.Context, w *databricks.WorkspaceClient, s aircmd.SSHServer) error {
				return ssh.UploadServerBinaries(ctx, w, attachOptions(s), s.ReleasesDir)
			},
			CreateKeys: func(ctx context.Context, w *databricks.WorkspaceClient, s aircmd.SSHServer) (string, error) {
				return ssh.CreateSessionKeys(ctx, w, attachOptions(s))
			},
			Connect: func(ctx context.Context, w *databricks.WorkspaceClient, s aircmd.SSHServer) error {
				return ssh.Attach(ctx, w, attachOptions(s))
			},
			DeleteScope:  ssh.DeleteSessionScope,
			NotConnected: ssh.IsNotConnected,
		}))
	}
	return spec
}

func attachOptions(s aircmd.SSHServer) ssh.AttachOptions {
	return ssh.AttachOptions{
		ConnectionName:    s.Session,
		Check:             s.Check,
		Timeout:           s.Timeout,
		IDE:               s.IDE,
		AdditionalArgs:    s.Args,
		AutoApprove:       s.AutoApprove,
		SkipSettingsCheck: s.SkipSettingsCheck,
	}
}

func sandboxSpec() root.CommandSpec {
	spec := sandbox.Spec
	spec.Build = func(ctx context.Context, cmd *cobra.Command) {
		sandbox.Spec.Build(ctx, cmd)
		deps := sandboxssh.CommandDependencies{ResolveName: sandbox.ResolveSSHName, Complete: sandbox.CompleteSandboxIDs}
		cmd.AddCommand(sandboxssh.NewServerCommand(), sandboxssh.NewSSHCommand(deps), sandboxssh.NewSSHSetupCommand(deps))
	}
	return spec
}

// topLevelSpecs returns the specs of the CLI's top-level commands.
func topLevelSpecs() []root.CommandSpec {
	specs := []root.CommandSpec{
		withGroups(account.Spec, account.Groups()),
		airSpec(),
		aitoolscmd.Spec,
		api.Spec,
		auth.Spec,
		completion.Spec,
		bundle.Spec,
		cache.Spec,
		experimental.Spec,
		feedback.Spec,
		psql.Spec,
		configure.Spec,
		fs.Spec,
		labs.Spec,
		sandboxSpec(),
		sync.Spec,
		version.Spec,
		quickstart.Spec,
		selftest.Spec,
		ssh.Spec,
	}
	// Hand-written commands that replace a generated workspace command of the
	// same name. Cobra resolves duplicate names by position after an unstable
	// sort, so the generated command must not be added at all.
	replaced := map[string]bool{
		sandbox.Spec.Name(): true,
	}
	for _, spec := range workspace.All() {
		if !replaced[spec.Name()] {
			specs = append(specs, workspaceSpec(spec))
		}
	}
	return specs
}
