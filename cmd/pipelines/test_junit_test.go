package pipelines

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/exitcode"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestJUnitCaseName(t *testing.T) {
	tests := []struct {
		testID, className, name string
	}{
		{"tests/test_orders.py::test_backfill", "tests.test_orders", "test_backfill"},
		{"tests/test_orders.py::TestOrders::test_tax[a-b]", "tests.test_orders.TestOrders", "test_tax[a-b]"},
		// A parameter ID may contain "::".
		{"tests/test_a.py::test_cast[a::int]", "tests.test_a", "test_cast[a::int]"},
		{"tests/test_a.py::TestCast::test_cast[a::int]", "tests.test_a.TestCast", "test_cast[a::int]"},
		{"tests/test_orders.py", "", "tests.test_orders"},
		{"/Workspace/Users/someone@example.com/tests/test_x.py::test_x", "Workspace.Users.someone@example.com.tests.test_x", "test_x"},
		// A bracket in a folder name is part of the path, not a parameter ID.
		{"tests/[weird]/test_a.py::test_x", "tests.[weird].test_a", "test_x"},
	}
	for _, tc := range tests {
		className, name := junitCaseName(tc.testID)
		assert.Equal(t, tc.className, className, tc.testID)
		assert.Equal(t, tc.name, name, tc.testID)
	}
}

func TestWriteJUnitReport(t *testing.T) {
	ev := newTestEvents(t)
	// Acceptance tests cover each outcome. This covers what the test server does not send:
	// multi-line and truncated details, and text that XML must escape.
	const project = "/Workspace/Users/someone@example.com/.bundle/orders/dev/files"
	run := newTestRun()
	for _, e := range []testPipelineEvent{
		ev.testCase(project+"/tests/test_a.py::test_bad", "FAILED", "",
			`"error": {"exceptions": [{"class_name": "AssertionError", "message": "assert 1 == 2\nwhere 1 = f()"}]}`,
			`"truncation": {"truncated_fields": [{"field_name": "error"}]}`),
		ev.testCase(project+"/tests/test_a.py::test_setup", "ERROR", "",
			`"error": {"exceptions": [{"class_name": "RuntimeError", "message": "fixture <db> failed"}]}`),
	} {
		run.add(e)
	}

	path := filepath.Join(t.TempDir(), "report.xml")
	require.NoError(t, writeJUnitReport(path, newJUnitReport("orders", "u1", project, run, "")))

	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, `<?xml version="1.0" encoding="UTF-8"?>
<testsuites>
  <testsuite name="orders" tests="2" failures="1" errors="1" skipped="0">
    <testcase classname="tests.test_a" name="test_bad">
      <failure message="AssertionError: assert 1 == 2">AssertionError: assert 1 == 2&#xA;where 1 = f()&#xA;(details truncated)</failure>
    </testcase>
    <testcase classname="tests.test_a" name="test_setup">
      <error message="RuntimeError: fixture &lt;db&gt; failed">RuntimeError: fixture &lt;db&gt; failed</error>
    </testcase>
  </testsuite>
</testsuites>
`, string(data))
}

func TestTestReportJoinsWriteErrors(t *testing.T) {
	report := &testReport{path: filepath.Join(t.TempDir(), "missing", "report.xml"), out: io.Discard, suiteName: "orders"}
	runErr := errors.New("update u1 is FAILED")
	err := report.finish(t.Context(), "u1", newTestRun(), runErr.Error(), runErr)
	require.ErrorIs(t, err, runErr)
	assert.ErrorContains(t, err, "failed to write JUnit report")
}

// The update and the report fail independently, so the command exits with the lower code: a report directory that
// does not exist is a file system failure, which a retry of the service request does not fix.
func TestTestReportWriteErrorExitStatus(t *testing.T) {
	report := &testReport{path: filepath.Join(t.TempDir(), "missing", "report.xml"), out: io.Discard, suiteName: "orders"}
	runErr := fmt.Errorf("reading update u1: %w", &apierr.APIError{StatusCode: 500, ErrorCode: "INTERNAL_ERROR", Message: "m"})
	assert.Equal(t, exitcode.FileSystem, exitcode.FromError(report.finish(t.Context(), "u1", newTestRun(), runErr.Error(), runErr)))
	assert.Equal(t, exitcode.FileSystem, exitcode.FromError(report.failed(t.Context(), runErr)))
}

func TestJUnitReportProblemEntry(t *testing.T) {
	report := newJUnitReport("orders", "u1", "", newTestRun(), "RUN INCOMPLETE: the update was canceled.")
	cases := report.Suites[0].Cases
	require.Len(t, cases, 1)
	assert.Equal(t, junitCommandEntryName, cases[0].Name)
	assert.Equal(t, "RUN INCOMPLETE: the update was canceled.", cases[0].Error.Message)
	assert.Equal(t, "RUN INCOMPLETE: the update was canceled.\nUpdate: u1", cases[0].Error.Text)
}

// A run whose failure was already printed, such as failed tests, exits 1 when the report can't be written either:
// the write error is printed, and the code stays the lower one.
func TestTestReportWriteErrorAfterPrintedRunError(t *testing.T) {
	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	report := &testReport{path: filepath.Join(t.TempDir(), "missing", "report.xml"), out: io.Discard, suiteName: "orders"}
	err := report.finish(ctx, "u1", newTestRun(), "2 tests failed", root.ErrAlreadyPrinted)
	assert.ErrorIs(t, err, root.ErrAlreadyPrinted)
	assert.Equal(t, exitcode.Failure, root.ExitStatus(err))
	assert.Contains(t, stderr.String(), "Error: failed to write JUnit report")
}

// A failure printed as a diagnostic, such as a target the bundle does not define, keeps its code: the write error is
// logged as another diagnostic, and the command exits with the lowest code among them.
func TestTestReportWriteErrorAfterPrintedDiagnostic(t *testing.T) {
	ctx := logdiag.InitContext(cmdio.MockDiscard(t.Context()))
	logdiag.SetCollect(ctx, true)
	logdiag.LogError(ctx, exitcode.AsUsage(errors.New(`target "missing" is not defined`)))
	report := &testReport{path: filepath.Join(t.TempDir(), "missing", "report.xml"), out: io.Discard, suiteName: "orders"}
	err := report.failed(ctx, root.ErrAlreadyPrinted)
	assert.ErrorIs(t, err, root.ErrAlreadyPrinted)
	logged := logdiag.GetErrorDiagnostics(ctx)
	require.Len(t, logged, 2)
	assert.Equal(t, exitcode.Usage, root.ExitStatus(logged[0].Diagnostic.Err))
	assert.Equal(t, exitcode.FileSystem, root.ExitStatus(logged[1].Diagnostic.Err))
	assert.Contains(t, logged[1].Diagnostic.Summary, "failed to write JUnit report")
}
