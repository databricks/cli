package interp

import (
	"context"

	"github.com/databricks/cli/bundle/config/variable"
	"github.com/databricks/databricks-sdk-go/service/iam"
)

// Inputs are the values the rules read from outside the files: the command line, the environment
// and the effects of the spec (§6). The interpreter makes no call of its own; the caller gives both
// the live pipeline and the interpreter the same values.
type Inputs struct {
	// Target is --target, or "" when not given.
	Target string
	// Command is the CLI command being run (validate, deploy, destroy, summary, unbind, ...): the spec's
	// command(). "" when the caller runs the phases outside a command.
	Command string
	// Vars are the --var k=v flags.
	Vars []string
	// Flags are the other flags a rule reads, by name, when given: cluster-id, compute-id.
	Flags map[string]string
	// Env is the process environment the rules read (DATABRICKS_*, BUNDLE_VAR_*).
	Env map[string]string
	// Host is the effect host: the workspace host the SDK resolves for this run (the file's
	// workspace.host, else DATABRICKS_HOST, else the profile), as the config carries it after
	// URL normalization. Its cloud picks the tag charset (spec §12 tag_key). "" when none.
	Host string
	// User is the effect user: the current user as the workspace reports it. nil when unknown.
	User *iam.User
	// Git is the effect git: the repository of the bundle root. nil when the folder is not in one.
	Git *GitInfo
	// Lookup is the effect behind a variable with a lookup. nil when the caller has no workspace:
	// such a variable then has no value.
	Lookup LookupFunc
	// ScriptExit is the effect proc: the exit status of a script hook by its name (preinit,
	// postinit), the spec's script_exit(hook). nil when the caller runs no hook.
	ScriptExit map[string]int
	// CLIVersion is the version of the CLI of this run, the spec's cli_version(). "" is the version
	// of the build.
	CLIVersion string
}

// GitInfo is the effect git: the repository the bundle root is in, as git reports it. Its fields
// are "" when unknown. Branch is the branch checked out now; a user value for bundle.git.branch wins
// over it in the config, but not in the actual branch.
type GitInfo struct {
	// Worktree is the root of the worktree.
	Worktree  string
	Branch    string
	Commit    string
	OriginURL string
}

// LookupFunc resolves a variable with a lookup to the ID of what it names.
type LookupFunc func(ctx context.Context, l *variable.Lookup) (string, error)

// Stage is a cut point of the load, where the corpus compares the interpreter with the live
// pipeline: after the files are merged (StageLoad), after the selected target is merged
// (StageTarget), and after initialize has run (StageInit).
type Stage int

const (
	StageLoad Stage = iota
	StageTarget
	StageInit
)
