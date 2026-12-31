package aitools

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/experimental/libs/sqlcli"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/sqlexec"
	mocksql "github.com/databricks/databricks-sdk-go/experimental/mocks/service/sql"
	"github.com/databricks/databricks-sdk-go/service/sql"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// fastPoll keeps the package's polling tests from waiting on the engine's
// real 1s+ backoff.
var fastPoll = sqlexec.WithPollInterval(time.Millisecond, time.Millisecond)

func TestCleanSQL(t *testing.T) {
	tests := []struct {
		name string
		in   string
		out  string
	}{
		{"plain", "SELECT 1", "SELECT 1"},
		{"double quoted", `"SELECT 1"`, "SELECT 1"},
		{"single quoted", `'SELECT 1'`, "SELECT 1"},
		{"strips comments", "-- comment\nSELECT 1", "SELECT 1"},
		{"strips empty lines", "\n\nSELECT 1\n\n", "SELECT 1"},
		{"multiline", "SELECT\n  1\nFROM\n  dual", "SELECT\n1\nFROM\ndual"},
		{"empty", "", ""},
		{"only comments", "-- comment\n-- another", ""},
		{
			name: "multiline literal kept",
			in:   "SELECT 'first\n-- second\n\n    third ' AS v",
			out:  "SELECT 'first\n-- second\n\n    third ' AS v",
		},
		{
			name: "double quoted literal kept",
			in:   "SELECT \"a\n  -- b\" AS v\n  -- c",
			out:  "SELECT \"a\n  -- b\" AS v",
		},
		{
			name: "escaped quote",
			in:   "SELECT 'it\\'s\n  -- x' AS v",
			out:  "SELECT 'it\\'s\n  -- x' AS v",
		},
		{
			name: "doubled quote",
			in:   "SELECT 'a''\n  -- b' AS v",
			out:  "SELECT 'a''\n  -- b' AS v",
		},
		{
			name: "escaped backslash ends literal",
			in:   "SELECT 'a\\\\'\n  -- c\nFROM t",
			out:  "SELECT 'a\\\\'\nFROM t",
		},
		{
			name: "raw string",
			in:   "SELECT r'C:\\'\n  -- c\nFROM t",
			out:  "SELECT r'C:\\'\nFROM t",
		},
		{
			name: "backtick identifier",
			in:   "SELECT 1 AS `it's`\n  -- c\nFROM t",
			out:  "SELECT 1 AS `it's`\nFROM t",
		},
		{
			name: "quote in line comment",
			in:   "SELECT 1 -- it's\n  -- c\nFROM t",
			out:  "SELECT 1 -- it's\nFROM t",
		},
		{
			name: "lone quote",
			in:   `'`,
			out:  `'`,
		},
		{
			name: "blank line in block comment",
			in:   "/* a\n\n*/\nSELECT 1",
			out:  "/* a\n*/\nSELECT 1",
		},
		{
			name: "crlf literal",
			in:   "SELECT 'a\r\n  -- b\r\n' AS v\r\n  -- c\r\nFROM t\r\n",
			out:  "SELECT 'a\r\n  -- b\r\n' AS v\nFROM t",
		},
		{
			name: "dash line closes block comment",
			in:   "/* header\n-- ---- */\nSELECT 1",
			out:  "/* header\n-- ---- */\nSELECT 1",
		},
		{
			name: "dollar body",
			in:   "CREATE FUNCTION f() RETURNS INT LANGUAGE PYTHON AS $$\ndef g():\n    # it's $1\n    return 1\n\nreturn g()\n$$\n  -- c",
			out:  "CREATE FUNCTION f() RETURNS INT LANGUAGE PYTHON AS $$\ndef g():\n    # it's $1\n    return 1\n\nreturn g()\n$$",
		},
		{
			name: "keyword before quote is not raw",
			in:   "SELECT 1 WHERE a OR'it\\'s' = b\n  -- c\nFROM t",
			out:  "SELECT 1 WHERE a OR'it\\'s' = b\nFROM t",
		},
		{
			name: "quote in nested block comment",
			in:   "SELECT /* a /* b */ it's\n */ 1\n  -- c\nFROM t",
			out:  "SELECT /* a /* b */ it's\n*/ 1\nFROM t",
		},
		{
			name: "trailing space in literal kept",
			in:   "SELECT 'a   \nb' AS v",
			out:  "SELECT 'a   \nb' AS v",
		},
		{
			name: "backslash in backtick identifier",
			in:   "SELECT 1 AS `a\\`\n  -- c\nFROM t",
			out:  "SELECT 1 AS `a\\`\nFROM t",
		},
		{
			name: "raw string at line start",
			in:   "SELECT\nr'C:\\'\n  -- c\nFROM t",
			out:  "SELECT\nr'C:\\'\nFROM t",
		},
		{
			name: "bare cr ends full-line comment",
			in:   "-- note\rSELECT 1",
			out:  "SELECT 1",
		},
		{
			name: "bare cr ends inline comment",
			in:   "SELECT 1 AS a -- it's\r, 'x\n  -- y' AS b",
			out:  "SELECT 1 AS a -- it's\r, 'x\n  -- y' AS b",
		},
		{
			name: "bare cr in literal kept",
			in:   "SELECT 'a\r  b' AS v",
			out:  "SELECT 'a\r  b' AS v",
		},
		{
			name: "continued full-line comment dropped",
			in:   "SELECT 1 AS a,\n-- note \\\n  3 AS c,\n  2 AS b",
			out:  "SELECT 1 AS a,\n2 AS b",
		},
		{
			name: "continued inline comment kept",
			in:   "SELECT 1 AS a -- note \\\n  it's\n  , 'x\n  -- y' AS b",
			out:  "SELECT 1 AS a -- note \\\nit's\n, 'x\n  -- y' AS b",
		},
		{
			name: "crlf after backslash ends comment",
			in:   "SELECT 1 AS a -- note \\\r\n, 2 AS b",
			out:  "SELECT 1 AS a -- note \\\r\n, 2 AS b",
		},
		{
			name: "crlf after backslash ends full-line comment",
			in:   "SELECT 1 AS a,\r\n-- note \\\r\n2 AS b",
			out:  "SELECT 1 AS a,\n2 AS b",
		},
		{
			name: "space after backslash kept",
			in:   "SELECT 1 AS a -- note \\ \n, 2 AS b",
			out:  "SELECT 1 AS a -- note \\ \n, 2 AS b",
		},
		{
			name: "tagged dollar body",
			in:   "CREATE FUNCTION f() RETURNS STRING LANGUAGE PYTHON AS $py$\n    # it's $$\n    return 'x'\n$py$\n  -- c",
			out:  "CREATE FUNCTION f() RETURNS STRING LANGUAGE PYTHON AS $py$\n    # it's $$\n    return 'x'\n$py$",
		},
		{
			name: "continued inline comment keeps blank line",
			in:   "SELECT 1 AS a -- note \\\n\n, 2 AS b",
			out:  "SELECT 1 AS a -- note \\\n\n, 2 AS b",
		},
		{
			name: "continued inline comment keeps dash line",
			in:   "SELECT 1 AS a -- note \\\n-- more\n, 2 AS b",
			out:  "SELECT 1 AS a -- note \\\n-- more\n, 2 AS b",
		},
		{
			name: "backslash outside comment trimmed",
			in:   "SELECT 1 \\  \nFROM t",
			out:  "SELECT 1 \\\nFROM t",
		},
		{
			name: "dollar without tag",
			in:   "SELECT ${x} AS v\n  -- it's\nFROM t",
			out:  "SELECT ${x} AS v\nFROM t",
		},
		{
			name: "backslash outside comment does not continue",
			in:   "SELECT 1 \\\n  -- c\nFROM t",
			out:  "SELECT 1 \\\nFROM t",
		},
		{
			name: "backslash in literal does not continue",
			in:   "SELECT 'a\\\n  -- b' AS v\n  -- c\nFROM t",
			out:  "SELECT 'a\\\n  -- b' AS v\nFROM t",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.out, cleanSQL(tc.in))
		})
	}
}

func TestIsRawStringPrefix(t *testing.T) {
	tests := []struct {
		before string
		want   bool
	}{
		{before: "", want: false},
		{before: "r", want: true},
		{before: "R", want: true},
		{before: "x = r", want: true},
		{before: "(R", want: true},
		{before: "x", want: false},
		{before: "a OR", want: false},
		{before: "col_r", want: false},
		{before: "c1r", want: false},
	}
	for _, tc := range tests {
		assert.Equal(t, tc.want, isRawStringPrefix(tc.before), "before=%q", tc.before)
	}
}

func TestExecuteAndPollImmediateSuccess(t *testing.T) {
	ctx := cmdio.MockDiscard(t.Context())
	mockAPI := mocksql.NewMockStatementExecutionInterface(t)

	mockAPI.EXPECT().ExecuteStatement(mock.Anything, mock.MatchedBy(func(req sql.ExecuteStatementRequest) bool {
		return req.WarehouseId == "wh-123" && req.Statement == "SELECT 1" &&
			req.WaitTimeout == "0s" &&
			req.OnWaitTimeout == sql.ExecuteStatementRequestOnWaitTimeoutContinue
	})).Return(&sql.StatementResponse{
		StatementId: "stmt-1",
		Status:      &sql.StatementStatus{State: sql.StatementStateSucceeded},
		Manifest:    &sql.ResultManifest{Schema: &sql.ResultSchema{Columns: []sql.ColumnInfo{{Name: "1"}}}},
		Result:      &sql.ResultData{DataArray: [][]string{{"1"}}},
	}, nil)

	stmt, err := executeAndPoll(ctx, sqlexec.New(mockAPI, "wh-123"), "SELECT 1", nil)
	require.NoError(t, err)
	assert.Equal(t, sql.StatementStateSucceeded, stmt.State)
	assert.Equal(t, "stmt-1", stmt.ID)
}

func TestExecuteAndPollPassesParameters(t *testing.T) {
	ctx := cmdio.MockDiscard(t.Context())
	mockAPI := mocksql.NewMockStatementExecutionInterface(t)

	params := []sql.StatementParameterListItem{
		{Name: "name", Value: "alice"},
		{Name: "since", Type: "DATE", Value: "2026-01-01"},
	}

	mockAPI.EXPECT().ExecuteStatement(mock.Anything, mock.MatchedBy(func(req sql.ExecuteStatementRequest) bool {
		return assert.ObjectsAreEqual(params, req.Parameters)
	})).Return(&sql.StatementResponse{
		StatementId: "stmt-1",
		Status:      &sql.StatementStatus{State: sql.StatementStateSucceeded},
	}, nil)

	_, err := executeAndPoll(ctx, sqlexec.New(mockAPI, "wh-123"), "SELECT * FROM t WHERE name = :name AND ts > :since", params)
	require.NoError(t, err)
}

func TestExecuteAndPollImmediateFailure(t *testing.T) {
	ctx := cmdio.MockDiscard(t.Context())
	mockAPI := mocksql.NewMockStatementExecutionInterface(t)

	mockAPI.EXPECT().ExecuteStatement(mock.Anything, mock.Anything).Return(&sql.StatementResponse{
		StatementId: "stmt-1",
		Status: &sql.StatementStatus{
			State: sql.StatementStateFailed,
			Error: &sql.ServiceError{
				ErrorCode: "SYNTAX_ERROR",
				Message:   "near 'SELCT': syntax error",
			},
		},
	}, nil)

	_, err := executeAndPoll(ctx, sqlexec.New(mockAPI, "wh-123"), "SELCT 1", nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "SYNTAX_ERROR")
	assert.Contains(t, err.Error(), "syntax error")
}

func TestExecuteAndPollWithPolling(t *testing.T) {
	ctx := cmdio.MockDiscard(t.Context())
	mockAPI := mocksql.NewMockStatementExecutionInterface(t)

	mockAPI.EXPECT().ExecuteStatement(mock.Anything, mock.Anything).Return(&sql.StatementResponse{
		StatementId: "stmt-1",
		Status:      &sql.StatementStatus{State: sql.StatementStatePending},
	}, nil)

	// First poll: still RUNNING.
	mockAPI.EXPECT().GetStatementByStatementId(mock.Anything, "stmt-1").Return(&sql.StatementResponse{
		StatementId: "stmt-1",
		Status:      &sql.StatementStatus{State: sql.StatementStateRunning},
	}, nil).Once()

	// Second poll: SUCCEEDED.
	mockAPI.EXPECT().GetStatementByStatementId(mock.Anything, "stmt-1").Return(&sql.StatementResponse{
		StatementId: "stmt-1",
		Status:      &sql.StatementStatus{State: sql.StatementStateSucceeded},
		Manifest:    &sql.ResultManifest{Schema: &sql.ResultSchema{Columns: []sql.ColumnInfo{{Name: "result"}}}},
		Result:      &sql.ResultData{DataArray: [][]string{{"42"}}},
	}, nil).Once()

	client := sqlexec.New(mockAPI, "wh-123", fastPoll)
	stmt, err := executeAndPoll(ctx, client, "SELECT 42", nil)
	require.NoError(t, err)
	assert.Equal(t, sql.StatementStateSucceeded, stmt.State)

	result, err := client.Results(ctx, stmt)
	require.NoError(t, err)
	assert.Equal(t, [][]string{{"42"}}, result.Rows)
}

func TestExecuteAndPollFailsDuringPolling(t *testing.T) {
	ctx := cmdio.MockDiscard(t.Context())
	mockAPI := mocksql.NewMockStatementExecutionInterface(t)

	mockAPI.EXPECT().ExecuteStatement(mock.Anything, mock.Anything).Return(&sql.StatementResponse{
		StatementId: "stmt-1",
		Status:      &sql.StatementStatus{State: sql.StatementStatePending},
	}, nil)

	mockAPI.EXPECT().GetStatementByStatementId(mock.Anything, "stmt-1").Return(&sql.StatementResponse{
		StatementId: "stmt-1",
		Status: &sql.StatementStatus{
			State: sql.StatementStateFailed,
			Error: &sql.ServiceError{ErrorCode: "RESOURCE_EXHAUSTED", Message: "warehouse unavailable"},
		},
	}, nil).Once()

	_, err := executeAndPoll(ctx, sqlexec.New(mockAPI, "wh-123", fastPoll), "SELECT 1", nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "RESOURCE_EXHAUSTED")
}

func TestExecuteAndPollCanceledContextCallsCancelExecution(t *testing.T) {
	ctx, cancel := context.WithCancel(cmdio.MockDiscard(t.Context()))
	mockAPI := mocksql.NewMockStatementExecutionInterface(t)

	mockAPI.EXPECT().ExecuteStatement(mock.Anything, mock.Anything).Return(&sql.StatementResponse{
		StatementId: "stmt-1",
		Status:      &sql.StatementStatus{State: sql.StatementStatePending},
	}, nil)

	// CancelExecution must be called when context is canceled (not just on
	// signal). Assert the RPC's own ctx is NOT canceled, otherwise the SDK
	// would short-circuit on ctx.Err() and never reach the warehouse.
	mockAPI.EXPECT().CancelExecution(mock.MatchedBy(func(c context.Context) bool {
		return c.Err() == nil
	}), sql.CancelExecutionRequest{
		StatementId: "stmt-1",
	}).Return(nil).Once()

	cancel()

	_, err := executeAndPoll(ctx, sqlexec.New(mockAPI, "wh-123"), "SELECT 1", nil)
	require.ErrorIs(t, err, root.ErrAlreadyPrinted)
}

func TestResolveWarehouseIDWithFlag(t *testing.T) {
	ctx := t.Context()
	id, err := resolveWarehouseID(ctx, nil, "explicit-id")
	require.NoError(t, err)
	assert.Equal(t, "explicit-id", id)
}

func TestPresentQueryError(t *testing.T) {
	assert.NoError(t, presentQueryError(nil))

	// Non-StatementError passes through unchanged.
	plain := errors.New("boom")
	assert.Equal(t, plain, presentQueryError(plain))

	err := presentQueryError(&sqlexec.StatementError{
		State:   sql.StatementStateFailed,
		Code:    "ERR",
		Message: "bad",
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "query failed: ERR bad")

	err = presentQueryError(&sqlexec.StatementError{State: sql.StatementStateCanceled})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "canceled")

	err = presentQueryError(&sqlexec.StatementError{State: sql.StatementStateClosed})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "closed")
}

func TestPresentQueryErrorMapKeyHint(t *testing.T) {
	err := presentQueryError(&sqlexec.StatementError{
		State:   sql.StatementStateFailed,
		Code:    "BAD_REQUEST",
		Message: "[UNRESOLVED_MAP_KEY.WITH_SUGGESTION] Cannot resolve column",
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Hint:")
	assert.Contains(t, err.Error(), "single quotes")
	assert.Contains(t, err.Error(), "--file")
}

func TestSelectQueryOutputMode(t *testing.T) {
	tests := []struct {
		name              string
		format            sqlcli.Format
		stdoutInteractive bool
		promptSupported   bool
		rowCount          int
		want              queryOutputMode
	}{
		{
			name:              "json flag always returns json",
			format:            sqlcli.OutputJSON,
			stdoutInteractive: true,
			promptSupported:   true,
			rowCount:          999,
			want:              queryOutputModeJSON,
		},
		{
			name:              "non interactive stdout returns json",
			format:            sqlcli.OutputText,
			stdoutInteractive: false,
			promptSupported:   true,
			rowCount:          5,
			want:              queryOutputModeJSON,
		},
		{
			name:              "missing stdin interactivity falls back to static table",
			format:            sqlcli.OutputText,
			stdoutInteractive: true,
			promptSupported:   false,
			rowCount:          sqlcli.StaticTableThreshold + 10,
			want:              queryOutputModeStaticTable,
		},
		{
			name:              "small results use static table",
			format:            sqlcli.OutputText,
			stdoutInteractive: true,
			promptSupported:   true,
			rowCount:          sqlcli.StaticTableThreshold,
			want:              queryOutputModeStaticTable,
		},
		{
			name:              "large results use interactive table",
			format:            sqlcli.OutputText,
			stdoutInteractive: true,
			promptSupported:   true,
			rowCount:          sqlcli.StaticTableThreshold + 1,
			want:              queryOutputModeInteractiveTable,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := selectQueryOutputMode(tc.format, tc.stdoutInteractive, tc.promptSupported, tc.rowCount)
			assert.Equal(t, tc.want, got)
		})
	}
}

// newTestCmd creates a minimal cobra.Command for testing resolveSQLs.
func newTestCmd() *cobra.Command {
	return &cobra.Command{Use: "test"}
}

func TestResolveSQLsFromFileFlag(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "query.sql")
	err := os.WriteFile(path, []byte("SELECT 1"), 0o644)
	require.NoError(t, err)

	cmd := newTestCmd()
	result, err := resolveSQLs(cmdio.MockDiscard(t.Context()), cmd, nil, []string{path})
	require.NoError(t, err)
	assert.Equal(t, []string{"SELECT 1"}, result)
}

func TestResolveSQLsFromFileFlagWithComments(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "query.sql")
	err := os.WriteFile(path, []byte("-- header comment\nSELECT 1\n-- trailing"), 0o644)
	require.NoError(t, err)

	cmd := newTestCmd()
	result, err := resolveSQLs(cmdio.MockDiscard(t.Context()), cmd, nil, []string{path})
	require.NoError(t, err)
	assert.Equal(t, []string{"SELECT 1"}, result)
}

func TestResolveSQLsMixedFileAndPositional(t *testing.T) {
	// --file paths are emitted before positional args, in flag order.
	dir := t.TempDir()
	path := filepath.Join(dir, "from-file.sql")
	err := os.WriteFile(path, []byte("SELECT 'from file'"), 0o644)
	require.NoError(t, err)

	cmd := newTestCmd()
	result, err := resolveSQLs(cmdio.MockDiscard(t.Context()), cmd, []string{"SELECT 'from arg'"}, []string{path})
	require.NoError(t, err)
	assert.Equal(t, []string{"SELECT 'from file'", "SELECT 'from arg'"}, result)
}

func TestResolveSQLsMultiplePositional(t *testing.T) {
	cmd := newTestCmd()
	result, err := resolveSQLs(cmdio.MockDiscard(t.Context()), cmd, []string{"SELECT 1", "SELECT 2", "SELECT 3"}, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"SELECT 1", "SELECT 2", "SELECT 3"}, result)
}

func TestResolveSQLsMultipleFiles(t *testing.T) {
	dir := t.TempDir()
	pathA := filepath.Join(dir, "a.sql")
	pathB := filepath.Join(dir, "b.sql")
	require.NoError(t, os.WriteFile(pathA, []byte("SELECT 'a'"), 0o644))
	require.NoError(t, os.WriteFile(pathB, []byte("SELECT 'b'"), 0o644))

	cmd := newTestCmd()
	result, err := resolveSQLs(cmdio.MockDiscard(t.Context()), cmd, nil, []string{pathA, pathB})
	require.NoError(t, err)
	assert.Equal(t, []string{"SELECT 'a'", "SELECT 'b'"}, result)
}

func TestResolveSQLsFromPositionalArg(t *testing.T) {
	cmd := newTestCmd()
	result, err := resolveSQLs(cmdio.MockDiscard(t.Context()), cmd, []string{"SELECT 42"}, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"SELECT 42"}, result)
}

func TestResolveSQLsAutoDetectsSQLFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "report.sql")
	err := os.WriteFile(path, []byte("SELECT * FROM sales"), 0o644)
	require.NoError(t, err)

	cmd := newTestCmd()
	result, err := resolveSQLs(cmdio.MockDiscard(t.Context()), cmd, []string{path}, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"SELECT * FROM sales"}, result)
}

func TestResolveSQLsNonexistentSQLFileTreatedAsString(t *testing.T) {
	cmd := newTestCmd()
	result, err := resolveSQLs(cmdio.MockDiscard(t.Context()), cmd, []string{"nonexistent.sql"}, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"nonexistent.sql"}, result)
}

func TestResolveSQLsUnreadableSQLFileReturnsError(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "locked.sql")
	err := os.WriteFile(path, []byte("SELECT 1"), 0o644)
	require.NoError(t, err)

	// Remove read permission to simulate an unreadable file.
	err = os.Chmod(path, 0o000)
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.Chmod(path, 0o644) })

	cmd := newTestCmd()
	_, err = resolveSQLs(cmdio.MockDiscard(t.Context()), cmd, []string{path}, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "permission denied")
}

func TestResolveSQLsFromStdin(t *testing.T) {
	cmd := newTestCmd()
	cmd.SetIn(strings.NewReader("SELECT 1 FROM stdin_test"))

	result, err := resolveSQLs(cmdio.MockDiscard(t.Context()), cmd, nil, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"SELECT 1 FROM stdin_test"}, result)
}

func TestResolveSQLsEmptyFileReturnsError(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "empty.sql")
	err := os.WriteFile(path, []byte(""), 0o644)
	require.NoError(t, err)

	cmd := newTestCmd()
	_, err = resolveSQLs(cmdio.MockDiscard(t.Context()), cmd, nil, []string{path})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "empty")
}

func TestResolveSQLsCommentsOnlyFileReturnsError(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "comments.sql")
	err := os.WriteFile(path, []byte("-- just a comment\n-- another"), 0o644)
	require.NoError(t, err)

	cmd := newTestCmd()
	_, err = resolveSQLs(cmdio.MockDiscard(t.Context()), cmd, nil, []string{path})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "empty")
}

func TestResolveSQLsBatchEmptyAtIndexReturnsIndexedError(t *testing.T) {
	cmd := newTestCmd()
	_, err := resolveSQLs(cmdio.MockDiscard(t.Context()), cmd, []string{"SELECT 1", "-- comment only", "SELECT 3"}, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "argv[2] is empty")
}

func TestResolveSQLsMissingFileReturnsError(t *testing.T) {
	cmd := newTestCmd()
	_, err := resolveSQLs(cmdio.MockDiscard(t.Context()), cmd, nil, []string{"/nonexistent/path/query.sql"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no such file")
}

func TestQueryCommandUnsupportedOutputReturnsError(t *testing.T) {
	cmd := newQueryCmd()
	cmd.PreRunE = nil
	cmd.SetArgs([]string{"--output", "xml", "SELECT 1"})
	err := cmd.Execute()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unsupported output format")
}

func TestQueryCommandBatchOutputRejection(t *testing.T) {
	// Multi-query mode is JSON-only. text and csv are rejected with an
	// actionable error before any API call.
	for _, format := range []string{"text", "csv"} {
		t.Run(format, func(t *testing.T) {
			cmd := newQueryCmd()
			cmd.PreRunE = nil
			cmd.SetArgs([]string{"--output", format, "SELECT 1", "SELECT 2"})
			err := cmd.Execute()
			require.Error(t, err)
			assert.Contains(t, err.Error(), "multiple queries require --output json")
		})
	}
}

func TestQueryCommandConcurrencyRejection(t *testing.T) {
	// errgroup.SetLimit(0) deadlocks; negative removes the cap entirely.
	// Both surprise users, so PreRunE rejects anything <= 0.
	for _, value := range []string{"0", "-1"} {
		t.Run(value, func(t *testing.T) {
			cmd := newQueryCmd()
			cmd.SetArgs([]string{"--concurrency", value, "--output", "json", "SELECT 1", "SELECT 2"})
			err := cmd.Execute()
			require.ErrorIs(t, err, errInvalidBatchConcurrency)
		})
	}
}

func TestQueryCommandRejectsInvalidParamBeforeWorkspaceClient(t *testing.T) {
	// Parameter validation runs in PreRunE before MustWorkspaceClient, so a
	// malformed flag returns an actionable error without auth/profile work.
	cmd := newQueryCmd()
	cmd.SetArgs([]string{"--param", "bad", "SELECT 1"})
	err := cmd.Execute()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "expected name=value")
}

func TestQueryCommandOutputFlagIsCaseInsensitive(t *testing.T) {
	cmd := newQueryCmd()
	cmd.PreRunE = nil
	cmd.SetArgs([]string{"--output", "JSON", "SELECT 1"})
	// "JSON" is lowercased and passes validation. The command proceeds to
	// WorkspaceClient and panics (no client in test), confirming validation passed.
	assert.Panics(t, func() { _ = cmd.Execute() })
}

func TestQueryCommandEnvVarOverridesDefault(t *testing.T) {
	cmd := newQueryCmd()
	cmd.PreRunE = nil
	ctx := env.Set(t.Context(), "DATABRICKS_OUTPUT_FORMAT", "json")
	cmd.SetContext(ctx)
	cmd.SetArgs([]string{"SELECT 1"})
	// Env var "json" is valid, so validation passes and the command proceeds
	// to WorkspaceClient (panics because no client in test context).
	assert.Panics(t, func() { _ = cmd.Execute() })
}

func TestQueryCommandInvalidEnvVarIsIgnored(t *testing.T) {
	cmd := newQueryCmd()
	cmd.PreRunE = nil
	ctx := env.Set(t.Context(), "DATABRICKS_OUTPUT_FORMAT", "xml")
	cmd.SetContext(ctx)
	cmd.SetArgs([]string{"SELECT 1"})
	// Invalid env value is silently ignored (falls back to default "text"),
	// so validation passes and the command proceeds to WorkspaceClient.
	assert.Panics(t, func() { _ = cmd.Execute() })
}

func TestQueryCommandExplicitFlagOverridesEnvVar(t *testing.T) {
	cmd := newQueryCmd()
	cmd.PreRunE = nil
	ctx := env.Set(t.Context(), "DATABRICKS_OUTPUT_FORMAT", "json")
	cmd.SetContext(ctx)
	cmd.SetArgs([]string{"--output", "csv", "SELECT 1"})
	// Explicit --output csv overrides env var. Validation passes,
	// command proceeds to WorkspaceClient.
	assert.Panics(t, func() { _ = cmd.Execute() })
}

func TestRenderCSVOutput(t *testing.T) {
	var buf strings.Builder
	err := renderCSV(&buf, []string{"id", "name"}, [][]string{{"1", "alice"}, {"2", "bob"}})
	require.NoError(t, err)
	assert.Equal(t, "id,name\r\n1,alice\r\n2,bob\r\n", buf.String())
}

func TestRenderCSVHeadersOnlyWhenNoRows(t *testing.T) {
	var buf strings.Builder
	err := renderCSV(&buf, []string{"id", "name"}, nil)
	require.NoError(t, err)
	assert.Equal(t, "id,name\r\n", buf.String())
}
