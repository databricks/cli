package root

import (
	"errors"
	"testing"

	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/exitcode"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/databricks-sdk-go/apierr"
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
	root.SetOut(&discard{})
	root.SetErr(&discard{})
	return ExitStatus(execute(t.Context(), root, args))
}

type discard struct{}

func (discard) Write(p []byte) (int, error) { return len(p), nil }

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

	logged := func(d diag.Diagnostic) func(*cobra.Command) error {
		return func(cmd *cobra.Command) error {
			ctx := logdiag.InitContext(cmd.Context())
			logdiag.SetCollect(ctx, true)
			cmd.SetContext(ctx)
			logdiag.LogDiag(ctx, d)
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
}

func TestExitStatusUnknownSubcommandOfGroup(t *testing.T) {
	// A command group reports an unknown subcommand from its RunE, after the body started.
	root := &cobra.Command{Use: "databricks", SilenceUsage: true, SilenceErrors: true}
	group := &cobra.Command{Use: "jobs", RunE: ReportUnknownSubcommand}
	group.AddCommand(&cobra.Command{Use: "list", RunE: func(*cobra.Command, []string) error { return nil }})
	root.AddCommand(group)
	root.SetOut(&discard{})
	root.SetErr(&discard{})
	assert.Equal(t, exitcode.Usage, ExitStatus(execute(t.Context(), root, []string{"jobs", "nope"})))
}

func TestExitStatusErrorFromPreRunHook(t *testing.T) {
	ctx := t.Context()
	// An unclassified error from before the body started is a usage error, such as a pre-run
	// hook rejecting conflicting flags, but a CLI defect stays a generic failure.
	assert.Equal(t, exitcode.Usage, ExitStatus(withExitStatus(ctx, errors.New("--profile conflicts with --host"), false)))
	assert.Equal(t, exitcode.Failure, ExitStatus(withExitStatus(ctx, &InvariantError{Err: errors.New("x was not built")}, false)))
	// A classified error keeps its class.
	assert.Equal(t, exitcode.Auth, ExitStatus(withExitStatus(ctx, &apierr.APIError{StatusCode: 401}, false)))
}
