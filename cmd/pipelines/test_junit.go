package pipelines

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/atomicfile"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/exitcode"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/logdiag"
)

type junitTestSuites struct {
	XMLName xml.Name         `xml:"testsuites"`
	Suites  []junitTestSuite `xml:"testsuite"`
}

type junitTestSuite struct {
	Name     string          `xml:"name,attr"`
	Tests    int             `xml:"tests,attr"`
	Failures int             `xml:"failures,attr"`
	Errors   int             `xml:"errors,attr"`
	Skipped  int             `xml:"skipped,attr"`
	Cases    []junitTestCase `xml:"testcase"`
}

type junitTestCase struct {
	ClassName string       `xml:"classname,attr,omitempty"`
	Name      string       `xml:"name,attr"`
	Time      string       `xml:"time,attr,omitempty"`
	Failure   *junitResult `xml:"failure"`
	Error     *junitResult `xml:"error"`
	Skipped   *junitResult `xml:"skipped"`
}

type junitResult struct {
	Message string `xml:"message,attr,omitempty"`
	Text    string `xml:",chardata"`
}

// junitCaseName splits a pytest test ID the way pytest's JUnit report does: the classname
// is the module path plus any class names, joined by dots. See
// https://docs.pytest.org/en/stable/how-to/output.html#creating-junitxml-format-files.
// A parameter ID in brackets, such as test_cast[a::int], stays with the test name. Brackets are
// looked for only after the file path, which can contain them too.
func junitCaseName(testID string) (string, string) {
	file, node, hasNode := strings.Cut(testID, "::")
	module := strings.ReplaceAll(strings.TrimSuffix(strings.TrimPrefix(file, "/"), ".py"), "/", ".")
	if !hasNode {
		return "", module
	}
	params := ""
	if i := strings.Index(node, "["); i >= 0 {
		node, params = node[:i], node[i:]
	}
	parts := strings.Split(node, "::")
	parts[len(parts)-1] += params
	classes := append([]string{module}, parts[:len(parts)-1]...)
	return strings.Join(classes, "."), parts[len(parts)-1]
}

func newJUnitResult(text string) *junitResult {
	message, _, _ := strings.Cut(text, "\n")
	return &junitResult{Message: message, Text: text}
}

// junitCommandEntryName names the failing entry that the command adds when the run itself has a
// problem, before or after the update starts, so that CI shows every such entry under one name.
const junitCommandEntryName = "pipelines test"

// junitNoResult is the error message of a collected case that has no final outcome.
const junitNoResult = "no result received"

// newJUnitReport has one entry per collected case; a case without a final outcome is an error,
// because CI tools treat skipped entries as passing.
// A non-empty problem, such as an incomplete run, adds a failing entry for the update so the
// report never passes by omission.
// Cases are named relative to projectFolder, as pytest names them, so that the names do not depend on
// the working directory.
func newJUnitReport(suiteName, updateID, projectFolder string, run *testRun, problem string) junitTestSuites {
	suite := junitTestSuite{Name: suiteName}
	for _, c := range run.cases {
		entry := junitTestCase{}
		entry.ClassName, entry.Name = junitCaseName(relativeTestID(projectFolder, c.id))
		if d, ok := c.duration(); ok {
			entry.Time = fmt.Sprintf("%.3f", d.Seconds())
		}

		details := ""
		if c.errorDetail != nil {
			details = errorDetailText(c.errorDetail)
		}
		if c.detailsTruncated {
			details = strings.TrimPrefix(details+"\n(details truncated)", "\n")
		}
		switch c.status {
		case testCasePassed:
		case testCaseFailed:
			entry.Failure = newJUnitResult(details)
			suite.Failures++
		case testCaseError:
			entry.Error = newJUnitResult(details)
			suite.Errors++
		case testCaseSkipped:
			entry.Skipped = &junitResult{}
			suite.Skipped++
		default:
			entry.Error = &junitResult{Message: junitNoResult}
			suite.Errors++
		}
		suite.Cases = append(suite.Cases, entry)
	}

	if problem != "" {
		suite.Cases = append(suite.Cases, junitTestCase{
			Name:  junitCommandEntryName,
			Error: newJUnitResult(problem + "\nUpdate: " + updateID),
		})
		suite.Errors++
	}
	suite.Tests = len(suite.Cases)
	return junitTestSuites{Suites: []junitTestSuite{suite}}
}

// testReport writes the JUnit report of a test run to path, if --junit-xml is set.
type testReport struct {
	path          string
	out           io.Writer
	suiteName     string
	projectFolder string
}

// finish writes the report of a run that ended with runErr. A write error is joined with runErr,
// so that neither is lost, or printed if runErr was (printWriteError).
func (r *testReport) finish(ctx context.Context, updateID string, run *testRun, problem string, runErr error) error {
	if r.path == "" {
		return runErr
	}
	if err := writeJUnitReport(r.path, newJUnitReport(r.suiteName, updateID, r.projectFolder, run, problem)); err != nil {
		if runErr == nil {
			return err
		}
		if errors.Is(runErr, root.ErrAlreadyPrinted) {
			printWriteError(ctx, err)
			return runErr
		}
		return exitcode.Join(runErr, err)
	}
	fmt.Fprintf(r.out, "JUnit report: %s\n", filepath.ToSlash(r.path))
	return runErr
}

// failed writes a report with one failing entry for an error that ended the command before the
// update could be read, so that an older report does not survive. A write error is joined with
// err, as in finish.
func (r *testReport) failed(ctx context.Context, err error) error {
	if r.path == "" {
		return err
	}
	message := err.Error()
	printed := errors.Is(err, root.ErrAlreadyPrinted)
	if printed {
		// The error was printed as a diagnostic. Name it instead of the sentinel's text.
		message = "the project has errors, see the command output"
		if logdiag.IsSetup(ctx) && logdiag.GetFirstErrorSummary(ctx) != "" {
			message = logdiag.GetFirstErrorSummary(ctx)
		}
	}
	report := junitTestSuites{Suites: []junitTestSuite{{
		Name:   r.suiteName,
		Tests:  1,
		Errors: 1,
		Cases:  []junitTestCase{{Name: junitCommandEntryName, Error: newJUnitResult(message)}},
	}}}
	if writeErr := writeJUnitReport(r.path, report); writeErr != nil {
		if printed {
			printWriteError(ctx, writeErr)
			return err
		}
		return exitcode.Join(err, writeErr)
	}
	return err
}

// printWriteError prints a report write error next to a failure that the command already printed, so that the
// command exits with the lower of their codes, as for joined failures. With logged error diagnostics it is logged as
// one of them; otherwise it is only printed, and the printed failure exits 1, the lowest code there is.
func printWriteError(ctx context.Context, err error) {
	if logdiag.IsSetup(ctx) && logdiag.HasError(ctx) {
		logdiag.LogError(ctx, err)
		return
	}
	if renderErr := cmdio.RenderDiagnostics(ctx, diag.FromErr(err)); renderErr != nil {
		log.Debugf(ctx, "cannot print the report write error: %s", renderErr)
	}
}

// writeJUnitReport replaces the file at path with the report.
func writeJUnitReport(path string, report junitTestSuites) error {
	data, err := xml.MarshalIndent(report, "", "  ")
	if err != nil {
		return err
	}
	data = append([]byte(xml.Header), data...)
	data = append(data, '\n')
	// A partly written file would be read as a broken report, so the file is replaced at once.
	if err := atomicfile.Write(path, data, 0o644); err != nil {
		return fmt.Errorf("failed to write JUnit report: %w", err)
	}
	return nil
}
