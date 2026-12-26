package root

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"testing"

	"github.com/databricks/cli/libs/auth/storage"
	"github.com/databricks/cli/libs/auth/u2m"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/exitcode"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// runExit runs args under a root with one subcommand, "run", whose body is run and which has a
// required flag --name, and returns the exit status the CLI would exit with.
func runExit(t *testing.T, args []string, run func(cmd *cobra.Command) error) int {
	t.Helper()
	root := &cobra.Command{Use: "databricks", SilenceUsage: true, SilenceErrors: true}
	sub := &cobra.Command{
		Use:  "run",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return run(cmd) },
	}
	sub.Flags().String("name", "", "")
	require.NoError(t, sub.MarkFlagRequired("name"))
	root.AddCommand(sub)
	root.SetFlagErrorFunc(flagErrorFunc)
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	return ExitStatus(execute(t.Context(), root, args))
}

func fail(err error) func(*cobra.Command) error {
	return func(*cobra.Command) error { return err }
}

func TestExitStatusUsageErrors(t *testing.T) {
	notRun := func(*cobra.Command) error {
		t.Fatal("the command body must not run")
		return nil
	}
	assert.Equal(t, exitcode.Usage, runExit(t, []string{"nope"}, notRun), "unknown command")
	assert.Equal(t, exitcode.Usage, runExit(t, []string{"run", "--name", "x", "--bogus"}, notRun), "unknown flag")
	assert.Equal(t, exitcode.Usage, runExit(t, []string{"run", "--name", "x", "extra"}, notRun), "unexpected argument")
	assert.Equal(t, exitcode.Usage, runExit(t, []string{"run"}, notRun), "missing required flag")
}

func TestExitStatusFromCommandBody(t *testing.T) {
	ok := []string{"run", "--name", "x"}
	assert.Equal(t, 0, runExit(t, ok, fail(nil)))
	// An unclassified error from the body is a generic failure, not a usage error.
	assert.Equal(t, exitcode.Failure, runExit(t, ok, fail(errors.New("boom"))))
	assert.Equal(t, exitcode.Rejected, runExit(t, ok, fail(&apierr.APIError{StatusCode: 404, Message: "m"})))
	// A status the command chose stays.
	assert.Equal(t, 9, runExit(t, ok, fail(&ExitStatusError{Status: 9, Err: errors.New("x")})))
}

func TestExitStatusFromPrintedDiagnostic(t *testing.T) {
	ok := []string{"run", "--name", "x"}

	logged := func(ds ...diag.Diagnostic) func(*cobra.Command) error {
		return func(cmd *cobra.Command) error {
			ctx := logdiag.InitContext(cmd.Context())
			logdiag.SetCollect(ctx, true)
			cmd.SetContext(ctx)
			for _, d := range ds {
				logdiag.LogDiag(ctx, d)
			}
			return ErrAlreadyPrinted
		}
	}

	// A diagnostic made from an error has its error's code.
	fromErr := diag.FromErr(&apierr.APIError{StatusCode: 503, Message: "m"})[0]
	assert.Equal(t, exitcode.Transient, runExit(t, ok, logged(fromErr)))

	// One that points into the configuration is a configuration that does not validate.
	invalid := diag.Errorf("name is required")[0]
	invalid.Locations = []diag.Location{{File: "databricks.yml", Line: 1, Column: 1}}
	assert.Equal(t, exitcode.Usage, runExit(t, ok, logged(invalid)))

	assert.Equal(t, exitcode.Failure, runExit(t, ok, logged(diag.Errorf("something failed")[0])))

	// Of several, the lowest code, in whatever order they were logged.
	notFound := diag.FromErr(&apierr.APIError{StatusCode: 404, Message: "m"})[0]
	assert.Equal(t, exitcode.Rejected, runExit(t, ok, logged(fromErr, notFound)))
	assert.Equal(t, exitcode.Rejected, runExit(t, ok, logged(notFound, fromErr)))
	// An error that follows from another one does not choose the status, unless it is all there is.
	skipped := diag.FromErr(exitcode.AsConsequence(errors.New("jobs.b: dependency failed: jobs.a")))[0]
	assert.Equal(t, exitcode.Transient, runExit(t, ok, logged(fromErr, skipped)))
	assert.Equal(t, exitcode.Failure, runExit(t, ok, logged(skipped)))
	// A first error with no summary counts too.
	assert.Equal(t, exitcode.Failure, runExit(t, ok, logged(diag.FromErr(errors.New(""))[0], fromErr)))
}

func TestExitStatusUnknownSubcommandOfGroup(t *testing.T) {
	// A command group reports an unknown subcommand from its RunE, after the body started.
	root := &cobra.Command{Use: "databricks", SilenceUsage: true, SilenceErrors: true}
	group := &cobra.Command{Use: "jobs", RunE: ReportUnknownSubcommand}
	group.AddCommand(&cobra.Command{Use: "list", RunE: func(*cobra.Command, []string) error { return nil }})
	root.AddCommand(group)
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	assert.Equal(t, exitcode.Usage, ExitStatus(execute(t.Context(), root, []string{"jobs", "nope"})))
}

func TestRejectedByCobra(t *testing.T) {
	root := &cobra.Command{Use: "databricks"}
	sub := &cobra.Command{Use: "run", Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error { return nil }}
	sub.Flags().String("name", "", "")
	require.NoError(t, sub.MarkFlagRequired("name"))
	root.AddCommand(sub)

	// Only the error that cobra's own check gives for these args.
	assert.True(t, rejectedByCobra(root, []string{"run"}, sub.ValidateRequiredFlags()))
	// Cobra parsed the flags while it ran the command, which leaves the positional arguments.
	require.NoError(t, sub.ParseFlags([]string{"extra"}))
	assert.True(t, rejectedByCobra(root, []string{"run", "extra"}, sub.ValidateArgs([]string{"extra"})))
	_, _, unknown := root.Find([]string{"nope"})
	assert.True(t, rejectedByCobra(root, []string{"nope"}, unknown))
	// A command's own error, also for args that cobra would reject.
	assert.False(t, rejectedByCobra(root, []string{"run"}, errors.New("canceled")))
}

func TestExitStatusUsageAfterHintChangedText(t *testing.T) {
	// The hook leaves a client for an account console host on the context, so execute appends the account-console
	// note to the text of the required-flag error that cobra returns after it.
	root := &cobra.Command{Use: "databricks", SilenceUsage: true, SilenceErrors: true}
	sub := &cobra.Command{
		Use: "run",
		PreRunE: func(cmd *cobra.Command, _ []string) error {
			w := &databricks.WorkspaceClient{Config: &config.Config{Host: "https://accounts.cloud.databricks.com"}}
			cmd.SetContext(cmdctx.SetWorkspaceClient(cmd.Context(), w))
			return nil
		},
		RunE: func(*cobra.Command, []string) error { return nil },
	}
	sub.Flags().String("name", "", "")
	require.NoError(t, sub.MarkFlagRequired("name"))
	root.AddCommand(sub)
	var stderr bytes.Buffer
	root.SetOut(io.Discard)
	root.SetErr(&stderr)

	assert.Equal(t, exitcode.Usage, ExitStatus(execute(t.Context(), root, []string{"run"})))
	assert.Contains(t, stderr.String(), "account console host", "the hint changed the printed text")
}

func TestAlreadyPrintedOfNilFails(t *testing.T) {
	assert.Equal(t, exitcode.Failure, ExitStatus(AlreadyPrinted(nil)))
}

func TestExitStatusOwnExitStatus(t *testing.T) {
	ctx := t.Context()
	cmd := &cobra.Command{Annotations: map[string]string{OwnExitStatus: "true"}}
	// A command with exit statuses of its own exits 1 for any failure it does not set a status for.
	assert.Equal(t, exitcode.Failure, ExitStatus(withExitStatus(ctx, cmd, nil, errors.New("unknown flag"), nil)))
	assert.Equal(t, exitcode.Failure, ExitStatus(withExitStatus(ctx, cmd, nil, &apierr.APIError{StatusCode: 503}, nil)))
	assert.Equal(t, 2, ExitStatus(withExitStatus(ctx, cmd, nil, &ExitStatusError{Status: 2, Err: errors.New("x")}, nil)))
}

func TestExitStatusErrorFromPreRunHook(t *testing.T) {
	newRoot := func(preRun func(*cobra.Command, []string) error) *cobra.Command {
		root := &cobra.Command{Use: "databricks", SilenceUsage: true, SilenceErrors: true}
		sub := &cobra.Command{Use: "run", PreRunE: preRun, RunE: func(*cobra.Command, []string) error { return nil }}
		sub.Flags().String("name", "", "")
		require.NoError(t, sub.MarkFlagRequired("name"))
		root.AddCommand(sub)
		root.SetOut(io.Discard)
		root.SetErr(io.Discard)
		return root
	}

	// A hook's own error is not a usage error.
	failing := newRoot(func(*cobra.Command, []string) error { return errors.New("canceled") })
	assert.Equal(t, exitcode.Failure, ExitStatus(execute(t.Context(), failing, []string{"run", "--name", "x"})))
	// Cobra runs the hooks before it checks required flags, so the hook's error is the one returned.
	assert.Equal(t, exitcode.Failure, ExitStatus(execute(t.Context(), failing, []string{"run"})))

	// After the hooks pass, cobra checks required flags: that is a usage error again.
	passing := newRoot(func(*cobra.Command, []string) error { return nil })
	assert.Equal(t, exitcode.Usage, ExitStatus(execute(t.Context(), passing, []string{"run"})))
	// The same tree runs again with the same result.
	assert.Equal(t, exitcode.Usage, ExitStatus(execute(t.Context(), passing, []string{"run"})))
	assert.Equal(t, 0, ExitStatus(execute(t.Context(), passing, []string{"run", "--name", "x"})))
}

func TestDiagnosticExitStatus(t *testing.T) {
	located := diag.Diagnostic{Summary: "x", Locations: []diag.Location{{File: "databricks.yml", Line: 1, Column: 1}}}
	assert.Equal(t, exitcode.Usage, diagnosticExitStatus(located, false))
	assert.Equal(t, exitcode.Failure, diagnosticExitStatus(diag.Diagnostic{Summary: "x"}, false))

	// An unclassified error from loading the configuration is a configuration error...
	assert.Equal(t, exitcode.Usage, diagnosticExitStatus(diag.FromErr(errors.New("target \"missing\" is not defined"))[0], true))
	// ...but not a program the configuration runs that exits non-zero, such as a preinit script.
	// The test binary exits non-zero on a flag it doesn't know, on every platform.
	script := exec.Command(os.Args[0], "-test.no-such-flag")
	err := script.Run()
	require.Error(t, err)
	assert.Equal(t, exitcode.Failure, diagnosticExitStatus(diag.FromErr(fmt.Errorf("failed to execute script: %w", err))[0], true))
}

func TestExitStatusLogin(t *testing.T) {
	assert.Equal(t, exitcode.Auth, ExitStatus(fmt.Errorf("w: %w", storage.ErrNotFound)), "no cached login")
	assert.Equal(t, exitcode.Auth, ExitStatus(&u2m.InvalidRefreshTokenError{}), "expired login")
	// A rejected refresh token comes as an HTTP 400 from the token endpoint; it needs a login.
	rejected := errors.Join(&apierr.APIError{StatusCode: 400}, storage.ErrNotFound)
	assert.Equal(t, exitcode.Auth, ExitStatus(rejected))
	// The same in a diagnostic that a bundle command printed.
	assert.Equal(t, exitcode.Auth, diagnosticExitStatus(diag.FromErr(rejected)[0], true))
	// Independent failures joined take the lowest code, also when one of them needs a login.
	assert.Equal(t, exitcode.FileSystem, ExitStatus(exitcode.Join(storage.ErrNotFound, fs.ErrNotExist)))
	assert.Equal(t, exitcode.Auth, ExitStatus(exitcode.Join(&apierr.APIError{StatusCode: 503}, storage.ErrNotFound)))
	assert.Equal(t, exitcode.FileSystem, ExitStatus(AlreadyPrinted(exitcode.Join(&apierr.APIError{StatusCode: 500}, fs.ErrNotExist))))
}
