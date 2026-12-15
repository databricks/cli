package root

import (
	"context"
	"os"

	"github.com/spf13/cobra"
)

// AfterCommand runs once after a runnable command succeeded, before any
// deferred agent hint and telemetry upload. It must not fail the command or
// write to stdout. It returns the signal that stopped it, or nil; Execute
// returns a *SignalExit after telemetry upload and log-file close so main can
// end the process by that signal.
type AfterCommand func(ctx context.Context, cmd *cobra.Command) os.Signal

// AfterLogin runs when `databricks auth login` saved the profile named
// profile. It may ask the user to install Databricks AI tools and install them.
// It must not fail the command or write to stdout. It returns the signal that
// stopped it, or nil; Execute then skips the AfterCommand hook and returns a
// *SignalExit after telemetry upload, so main ends the CLI by that signal.
type AfterLogin func(cmd *cobra.Command, profile string) os.Signal

// SignalExit is returned by Execute when an AfterCommand or AfterLogin hook was
// stopped by Signal after the command itself succeeded. Telemetry has already
// been uploaded and the log file closed; main re-raises Signal.
type SignalExit struct {
	Signal os.Signal
}

func (e *SignalExit) Error() string { return "stopped by " + e.Signal.String() }

// TreeOption configures a [Tree] created by [NewTree].
type TreeOption func(*Tree)

// WithAfterCommand registers the post-command callback that [Tree.Execute]
// runs after a runnable command succeeds. Leaving it unset (the default for
// in-process tests) disables post-command hooks.
func WithAfterCommand(fn AfterCommand) TreeOption {
	return func(t *Tree) { t.hooks.afterCommand = fn }
}

// WithAfterLogin registers the callback that [RunAfterLogin] runs. Leaving it
// unset (the default for in-process tests) makes RunAfterLogin do nothing.
func WithAfterLogin(fn AfterLogin) TreeOption {
	return func(t *Tree) { t.hooks.afterLogin = fn }
}

// RunAfterLogin runs the AfterLogin callback of the tree that runs cmd, if one
// is registered. `databricks auth login` calls it once it saved profile.
func RunAfterLogin(cmd *cobra.Command, profile string) {
	slot, ok := cmd.Context().Value(afterLoginKey{}).(*afterLoginSlot)
	if !ok || slot.fn == nil {
		return
	}
	slot.signal = slot.fn(cmd, profile)
}

// hooks are the callbacks that TreeOptions register on a Tree.
type hooks struct {
	afterCommand AfterCommand
	afterLogin   AfterLogin
}

// afterLoginKey holds the *afterLoginSlot of one Execute.
type afterLoginKey struct{}

// afterLoginSlot carries the AfterLogin callback of one Execute to
// RunAfterLogin, and the signal it returned back to Execute.
type afterLoginSlot struct {
	fn     AfterLogin
	signal os.Signal
}
