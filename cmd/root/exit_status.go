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

// rejectedByCobra reports whether err is cobra rejecting the command line args: an unknown command, or arguments,
// required flags or flag groups that are not valid. Cobra gives these errors no type of their own, so this runs its
// checks again on the command that args select and compares the text. Errors from parsing flags are marked as usage
// errors by the flag error functions instead.
func rejectedByCobra(root *cobra.Command, args []string, err error) bool {
	found, rest, findErr := root.Find(args)
	if findErr != nil {
		return findErr.Error() == err.Error()
	}
	positional := found.Flags().Args()
	if found.DisableFlagParsing {
		positional = rest
	}
	for _, check := range []error{found.ValidateArgs(positional), found.ValidateRequiredFlags(), found.ValidateFlagGroups()} {
		if check != nil && check.Error() == err.Error() {
			return true
		}
	}
	return false
}

// withExitStatus returns err with the exit status that its error chain alone does not show. A status the command
// chose stays; a command annotated with OwnExitStatus exits 1 for any other failure. A command that printed its errors
// as diagnostics and returned ErrAlreadyPrinted exits with the lowest status among them (logdiag). An InvalidArgsError,
// and cobra rejecting the command line args, is a usage error; an error from a hook or the body keeps the class of its
// chain. returned is err as cobra returned it, before execute added hints to its text, which the cobra check compares.
func withExitStatus(ctx context.Context, cmd *cobra.Command, args []string, err, returned error) error {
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
	if classify(err) == exitcode.Failure && rejectedByCobra(cmd.Root(), args, returned) {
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
