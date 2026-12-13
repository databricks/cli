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

// SignalExit is returned by Execute when an AfterCommand hook was stopped by
// Signal after the command itself succeeded. Telemetry has already been
// uploaded and the log file closed; main re-raises Signal.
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
	return func(t *Tree) { t.afterCommand = fn }
}
