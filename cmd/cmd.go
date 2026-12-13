package cmd

import (
	"context"
	"fmt"
	"strings"

	aircmd "github.com/databricks/cli/cmd/air"
	aitoolscmd "github.com/databricks/cli/cmd/aitools"
	appscmd "github.com/databricks/cli/cmd/apps"
	environmentscmd "github.com/databricks/cli/cmd/environments"
	"github.com/databricks/cli/cmd/psql"
	sandboxssh "github.com/databricks/cli/experimental/ssh/sandbox"
	ssh "github.com/databricks/cli/libs/ssh/cmd"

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

// runsInFakeWorkspace returns spec with a Build that marks the command as running in fake
// workspace mode, and the subcommands that refused names as refusing to run in it.
func runsInFakeWorkspace(spec root.CommandSpec, refused func() []string) root.CommandSpec {
	build := spec.Build
	spec.Build = func(ctx context.Context, cmd *cobra.Command) {
		build(ctx, cmd)
		root.RunsInFakeWorkspace(cmd)
		if refused == nil {
			return
		}
		for _, name := range refused() {
			sub, _, err := cmd.Find([]string{name})
			if err != nil || sub == cmd {
				panic(fmt.Sprintf("cmd: %s has no subcommand %q", cmd.Name(), name))
			}
			root.RefusesInFakeWorkspace(sub)
		}
	}
	return spec
}

// commandNames returns the names of cmds.
func commandNames(cmds []*cobra.Command) []string {
	names := make([]string, len(cmds))
	for i, c := range cmds {
		names[i] = c.Name()
	}
	return names
}

// refusedInFakeWorkspace names, per generated workspace command, the hand-written subcommands
// that refuse to run in fake workspace mode. They open connections or start programs of their
// own, which the fake does not stand in for.
var refusedInFakeWorkspace = map[string]func() []string{
	"apps":         func() []string { return commandNames(appscmd.Commands()) },
	"environments": func() []string { return commandNames(environmentscmd.Commands()) },
	// It keeps the conversations of the real host in a file of its own.
	"genie": func() []string { return []string{"ask"} },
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
		aircmd.Spec,
		aitoolscmd.Spec,
		runsInFakeWorkspace(api.Spec, nil),
		auth.Spec,
		runsInFakeWorkspace(completion.Spec, nil),
		runsInFakeWorkspace(bundle.Spec, nil),
		cache.Spec,
		experimental.Spec,
		feedback.Spec,
		psql.Spec,
		configure.Spec,
		runsInFakeWorkspace(fs.Spec, nil),
		labs.Spec,
		sandboxSpec(),
		sync.Spec,
		runsInFakeWorkspace(version.Spec, nil),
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
			specs = append(specs, runsInFakeWorkspace(workspaceSpec(spec), refusedInFakeWorkspace[spec.Name()]))
		}
	}
	return specs
}
