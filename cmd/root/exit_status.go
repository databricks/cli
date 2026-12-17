package root

import (
	"context"
	"errors"
	"os/exec"
	"slices"

	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/exitcode"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/spf13/cobra"
)

// OwnExitStatus is the cobra annotation of a command whose callers rely on exit statuses of its own: any failure it
// does not return with an ExitStatusError exits 1, rather than with the code of its class (libs/exitcode).
const OwnExitStatus = "own-exit-status"

// phase is how far cobra got in running a command when it failed.
type phase int

const (
	// Cobra was resolving the command and parsing its flags and arguments.
	phaseNotStarted phase = iota
	// A pre-run hook was running.
	phaseInHook
	// The pre-run hooks returned; cobra checks required flags and flag groups next.
	phaseHooksPassed
	// The command body was running.
	phaseRunning
)

// trackPhase wraps the pre-run hooks and the body of found, the command that cobra runs, to record in p which phase
// the run reached. Cobra rejects an unknown flag, a wrong number of arguments and a missing required flag with errors
// of no type of their own, and the phase is how execute tells them apart from the errors of a hook or the body. It
// returns a function that restores the hooks and the body, so a tree that runs again is not wrapped twice.
func trackPhase(found *cobra.Command, p *phase) (restore func()) {
	var restores []func()

	// Cobra runs only the nearest persistent pre-run hook in the command's ancestry.
	for c := found; c != nil; c = c.Parent() {
		if c.PersistentPreRunE != nil {
			restores = append(restores, trackRunE(&c.PersistentPreRunE, p, phaseInHook, phaseHooksPassed))
			break
		}
		if c.PersistentPreRun != nil {
			restores = append(restores, trackRun(&c.PersistentPreRun, p, phaseInHook, phaseHooksPassed))
			break
		}
	}
	if found.PreRunE != nil {
		restores = append(restores, trackRunE(&found.PreRunE, p, phaseInHook, phaseHooksPassed))
	} else if found.PreRun != nil {
		restores = append(restores, trackRun(&found.PreRun, p, phaseInHook, phaseHooksPassed))
	}
	if found.RunE != nil {
		restores = append(restores, trackRunE(&found.RunE, p, phaseRunning, phaseRunning))
	} else if found.Run != nil {
		restores = append(restores, trackRun(&found.Run, p, phaseRunning, phaseRunning))
	}

	return func() {
		for _, r := range restores {
			r()
		}
	}
}

// trackRunE replaces the function in slot with one that sets p to start while it runs and to done when it returns no
// error, and returns a function that puts the original back.
func trackRunE(slot *func(*cobra.Command, []string) error, p *phase, start, done phase) (restore func()) {
	orig := *slot
	*slot = func(cmd *cobra.Command, args []string) error {
		*p = start
		err := orig(cmd, args)
		if err == nil {
			*p = done
		}
		return err
	}
	return func() { *slot = orig }
}

// trackRun is trackRunE for a function that returns no error.
func trackRun(slot *func(*cobra.Command, []string), p *phase, start, done phase) (restore func()) {
	orig := *slot
	*slot = func(cmd *cobra.Command, args []string) {
		*p = start
		orig(cmd, args)
		*p = done
	}
	return func() { *slot = orig }
}

// withExitStatus returns err with the exit status that its error chain alone does not show. A status the command
// chose stays; a command annotated with OwnExitStatus exits 1 for any other failure. A command that printed its errors
// as diagnostics and returned ErrAlreadyPrinted exits with the lowest status among them (logdiag). An InvalidArgsError,
// and an unclassified error from cobra itself (before the pre-run hooks or between them and the body), is a usage
// error; an error from a hook or the body keeps the class of its chain.
func withExitStatus(ctx context.Context, cmd *cobra.Command, err error, p phase) error {
	if err == nil {
		return nil
	}
	if _, ok := errors.AsType[*ExitStatusError](err); ok {
		return err
	}
	if _, ok := cmd.Annotations[OwnExitStatus]; ok {
		return &ExitStatusError{Status: exitcode.Failure, Err: err}
	}
	if errors.Is(err, ErrAlreadyPrinted) {
		if logged := logdiag.GetErrorDiagnostics(ctx); len(logged) > 0 {
			// An error that only follows from another one, such as a resource skipped because its dependency failed,
			// says nothing about how the command failed.
			if causes := slices.DeleteFunc(slices.Clone(logged), func(e logdiag.ErrorDiagnostic) bool {
				return exitcode.IsConsequence(e.Diagnostic.Err)
			}); len(causes) > 0 {
				logged = causes
			}
			// The lowest code, so that the status does not depend on the order in which parallel work logged its
			// errors, and a transient code means that every failure may pass on retry.
			status := diagnosticExitStatus(logged[0].Diagnostic, logged[0].FromConfiguration)
			for _, e := range logged[1:] {
				status = min(status, diagnosticExitStatus(e.Diagnostic, e.FromConfiguration))
			}
			return &ExitStatusError{Status: status, Err: err}
		}
	}
	// The CLI's own argument errors are usage errors wherever they are raised: a command group's body reports an
	// unknown subcommand with one.
	if _, ok := errors.AsType[*InvalidArgsError](err); ok {
		return exitcode.AsUsage(err)
	}
	if (p == phaseNotStarted || p == phaseHooksPassed) && classify(err) == exitcode.Failure {
		return exitcode.AsUsage(err)
	}
	return err
}

// diagnosticExitStatus returns the exit status for a command that reported its failure as d. A diagnostic made from
// an error exits as that error would. One that was not, but points into the configuration, reports a configuration
// that does not validate. An unclassified failure from loading or validating the configuration is a usage error too.
func diagnosticExitStatus(d diag.Diagnostic, fromConfiguration bool) int {
	status := exitcode.Failure
	switch {
	case d.Err != nil:
		status = ExitStatus(d.Err)
	case len(d.Locations) > 0 || len(d.Paths) > 0:
		status = exitcode.Usage
	}
	// A program the configuration runs, such as a preinit script, that exits non-zero failed; it says nothing about the
	// configuration itself.
	_, programFailed := errors.AsType[*exec.ExitError](d.Err)
	if fromConfiguration && status == exitcode.Failure && !programFailed {
		status = exitcode.Usage
	}
	return status
}
