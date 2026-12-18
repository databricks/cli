package pipelines

import (
	"testing"

	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/databricks-sdk-go/experimental/mocks"
	"github.com/databricks/databricks-sdk-go/service/sql"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// runQueryWith runs SQL against a statement API that answers resp, with a
// default --limit of limit, and returns the output.
func runQueryWith(t *testing.T, output flags.Output, limit int, resp *sql.StatementResponse) (string, error) {
	m := mocks.NewMockWorkspaceClient(t)
	m.GetMockStatementExecutionAPI().EXPECT().ExecuteStatement(mock.Anything, mock.Anything).Return(resp, nil)

	ctx, out := cmdio.NewTestContextWithStdout(t.Context())
	cmd := &cobra.Command{}
	cmd.SetContext(cmdctx.SetWorkspaceClient(ctx, m.WorkspaceClient))
	cmd.SetOut(out)
	cmd.Flags().Var(&output, "output", "")
	var f queryFlags
	f.register(cmd, limit, "")
	f.warehouseID = "wh-1"

	err := runQuery(cmd, f, queryTarget{statement: "SELECT 1"})
	return out.String(), err
}

func succeeded(columns []string, rows [][]string) *sql.StatementResponse {
	resp := &sql.StatementResponse{StatementId: "s1", Status: &sql.StatementStatus{State: sql.StatementStateSucceeded}}
	if columns != nil {
		schema := &sql.ResultSchema{}
		for _, c := range columns {
			schema.Columns = append(schema.Columns, sql.ColumnInfo{Name: c})
		}
		resp.Manifest = &sql.ResultManifest{Schema: schema, TotalChunkCount: 1}
		resp.Result = &sql.ResultData{DataArray: rows}
	}
	return resp
}

func TestRunQuerySQLHintSaysFetch(t *testing.T) {
	out, err := runQueryWith(t, flags.OutputText, 2, succeeded([]string{"id"}, [][]string{{"0"}, {"1"}, {"2"}}))
	require.NoError(t, err)
	assert.Contains(t, out, "2 rows\nUse --limit <n> to fetch more rows.\n")
}

func TestRunQueryRejectsDuplicateColumnsInJSON(t *testing.T) {
	_, err := runQueryWith(t, flags.OutputJSON, 10, succeeded([]string{"id", "id"}, [][]string{{"1", "2"}}))
	assert.EqualError(t, err, `duplicate column name "id" in the result; give each column a unique alias`)
}

func TestRunQueryWithoutResultSet(t *testing.T) {
	out, err := runQueryWith(t, flags.OutputText, 10, succeeded(nil, nil))
	require.NoError(t, err)
	assert.Empty(t, out)

	out, err = runQueryWith(t, flags.OutputJSON, 10, succeeded(nil, nil))
	require.NoError(t, err)
	assert.Equal(t, "[]\n", out)
}

func TestRunQueryHintsALowerLimitWhenTheInlineResultIsTooLarge(t *testing.T) {
	resp := &sql.StatementResponse{StatementId: "s1", Status: &sql.StatementStatus{
		State: sql.StatementStateFailed,
		Error: &sql.ServiceError{ErrorCode: sql.ServiceErrorCodeBadRequest, Message: "Inline byte limit exceeded. Statements executed with disposition=INLINE can have a result size of at most 26214400 bytes."},
	}}
	_, err := runQueryWith(t, flags.OutputJSON, 10, resp)
	require.Error(t, err)
	assert.ErrorContains(t, err, "the result is too large to return inline; lower --limit: ")
	assert.ErrorContains(t, err, "Inline byte limit exceeded")
}

func TestRunQueryPassesOtherErrorsThrough(t *testing.T) {
	for name, serviceErr := range map[string]*sql.ServiceError{
		"raise_error": {ErrorCode: sql.ServiceErrorCodeBadRequest, Message: "[USER_RAISED_EXCEPTION] Inline byte limit exceeded SQLSTATE: P0001"},
		"other code":  {ErrorCode: sql.ServiceErrorCodeUnknown, Message: "Inline byte limit exceeded."},
	} {
		t.Run(name, func(t *testing.T) {
			resp := &sql.StatementResponse{StatementId: "s1", Status: &sql.StatementStatus{State: sql.StatementStateFailed, Error: serviceErr}}
			_, err := runQueryWith(t, flags.OutputJSON, 10, resp)
			require.Error(t, err)
			assert.NotContains(t, err.Error(), "lower --limit")
			assert.ErrorContains(t, err, serviceErr.Message)
		})
	}
}
