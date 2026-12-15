package sqlexec

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	mocksql "github.com/databricks/databricks-sdk-go/experimental/mocks/service/sql"
	"github.com/databricks/databricks-sdk-go/service/sql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// testClient returns a Client wired to a fresh mock with a near-zero poll
// interval so polling tests don't sleep.
func testClient(t *testing.T) (*Client, *mocksql.MockStatementExecutionInterface) {
	api := mocksql.NewMockStatementExecutionInterface(t)
	c := New(api, "wh-1", WithPollInterval(time.Millisecond, time.Millisecond))
	return c, api
}

func statusResp(state sql.StatementState) *sql.StatementResponse {
	return &sql.StatementResponse{StatementId: "stmt-1", Status: &sql.StatementStatus{State: state}}
}

func succeededResp(columns []string, dataArray [][]string) *sql.StatementResponse {
	var schema *sql.ResultSchema
	if columns != nil {
		cols := make([]sql.ColumnInfo, len(columns))
		for i, name := range columns {
			cols[i] = sql.ColumnInfo{Name: name}
		}
		schema = &sql.ResultSchema{Columns: cols}
	}
	return &sql.StatementResponse{
		StatementId: "stmt-1",
		Status:      &sql.StatementStatus{State: sql.StatementStateSucceeded},
		Manifest:    &sql.ResultManifest{Schema: schema},
		Result:      &sql.ResultData{DataArray: dataArray},
	}
}

func TestExecute(t *testing.T) {
	tests := []struct {
		name      string
		resp      *sql.StatementResponse
		want      [][]string
		errSubstr string
	}{
		{
			name: "succeeded with cell",
			resp: succeededResp([]string{"table_type"}, [][]string{{"METRIC_VIEW"}}),
			want: [][]string{{"METRIC_VIEW"}},
		},
		{
			name: "succeeded with no rows",
			resp: succeededResp([]string{"table_type"}, nil),
		},
		{
			name: "failed surfaces backend code and message",
			resp: &sql.StatementResponse{
				StatementId: "stmt-1",
				Status: &sql.StatementStatus{
					State: sql.StatementStateFailed,
					Error: &sql.ServiceError{ErrorCode: sql.ServiceErrorCodeBadRequest, Message: "boom"},
				},
			},
			errSubstr: "boom",
		},
		{
			name:      "canceled is not treated as success",
			resp:      statusResp(sql.StatementStateCanceled),
			errSubstr: "terminal state CANCELED",
		},
		{
			name:      "closed is not treated as success",
			resp:      statusResp(sql.StatementStateClosed),
			errSubstr: "terminal state CLOSED",
		},
		{
			name:      "missing status surfaces as error",
			resp:      &sql.StatementResponse{StatementId: "stmt-1"},
			errSubstr: "no status",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, api := testClient(t)
			api.EXPECT().ExecuteStatement(mock.Anything, mock.Anything).Return(tt.resp, nil).Once()

			got, err := c.Execute(t.Context(), "SELECT 1")
			if tt.errSubstr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.errSubstr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got.Rows)
		})
	}
}

func TestExecuteDDLReturnsEmptyResult(t *testing.T) {
	c, api := testClient(t)
	// DDL responses carry a status but no manifest or result block.
	api.EXPECT().ExecuteStatement(mock.Anything, mock.Anything).
		Return(statusResp(sql.StatementStateSucceeded), nil).Once()

	r, err := c.Execute(t.Context(), "CREATE VIEW v")
	require.NoError(t, err)
	assert.Empty(t, r.Columns)
	assert.Empty(t, r.Rows)
}

func TestExecuteSubmitTransportError(t *testing.T) {
	c, api := testClient(t)
	api.EXPECT().ExecuteStatement(mock.Anything, mock.Anything).
		Return(nil, errors.New("network down")).Once()

	_, err := c.Execute(t.Context(), "SELECT 1")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "execute statement")
	assert.Contains(t, err.Error(), "network down")
}

func TestExecutePollsUntilTerminal(t *testing.T) {
	c, api := testClient(t)
	api.EXPECT().ExecuteStatement(mock.Anything, mock.Anything).
		Return(statusResp(sql.StatementStatePending), nil).Once()
	api.EXPECT().GetStatementByStatementId(mock.Anything, "stmt-1").
		Return(statusResp(sql.StatementStateRunning), nil).Once()
	api.EXPECT().GetStatementByStatementId(mock.Anything, "stmt-1").
		Return(succeededResp([]string{"n"}, [][]string{{"polled"}}), nil).Once()

	got, err := c.Execute(t.Context(), "SELECT 1")
	require.NoError(t, err)
	assert.Equal(t, [][]string{{"polled"}}, got.Rows)
}

func TestExecuteUsesSyncWaitTimeout(t *testing.T) {
	api := mocksql.NewMockStatementExecutionInterface(t)
	c := New(api, "wh-1", WithWaitTimeout("25s"))
	api.EXPECT().ExecuteStatement(mock.Anything, mock.MatchedBy(func(req sql.ExecuteStatementRequest) bool {
		return req.WaitTimeout == "25s" &&
			req.OnWaitTimeout == sql.ExecuteStatementRequestOnWaitTimeoutContinue &&
			req.Disposition == sql.DispositionInline &&
			req.Format == sql.FormatJsonArray &&
			req.WarehouseId == "wh-1"
	})).Return(succeededResp(nil, nil), nil).Once()

	_, err := c.Execute(t.Context(), "SELECT 1")
	require.NoError(t, err)
}

func TestSubmitIsAsyncAndForwardsParameters(t *testing.T) {
	c, api := testClient(t)
	params := []sql.StatementParameterListItem{{Name: "since", Type: "DATE", Value: "2026-01-01"}}

	api.EXPECT().ExecuteStatement(mock.Anything, mock.MatchedBy(func(req sql.ExecuteStatementRequest) bool {
		return req.WaitTimeout == "0s" &&
			req.OnWaitTimeout == sql.ExecuteStatementRequestOnWaitTimeoutContinue &&
			assert.ObjectsAreEqual(params, req.Parameters)
	})).Return(statusResp(sql.StatementStatePending), nil).Once()

	s, err := c.Submit(t.Context(), "SELECT :since", WithParameters(params))
	require.NoError(t, err)
	assert.Equal(t, "stmt-1", s.ID)
	assert.Equal(t, sql.StatementStatePending, s.State)
}

func TestExecuteForwardsCatalogAndSchema(t *testing.T) {
	c, api := testClient(t)
	api.EXPECT().ExecuteStatement(mock.Anything, mock.MatchedBy(func(req sql.ExecuteStatementRequest) bool {
		return req.Catalog == "main" && req.Schema == "sales"
	})).Return(succeededResp(nil, nil), nil).Once()

	_, err := c.Execute(t.Context(), "SELECT * FROM orders", WithCatalog("main"), WithSchema("sales"))
	require.NoError(t, err)
}

func TestExecuteLeavesCatalogAndSchemaUnsetByDefault(t *testing.T) {
	c, api := testClient(t)
	api.EXPECT().ExecuteStatement(mock.Anything, mock.MatchedBy(func(req sql.ExecuteStatementRequest) bool {
		return req.Catalog == "" && req.Schema == ""
	})).Return(succeededResp(nil, nil), nil).Once()

	_, err := c.Execute(t.Context(), "SELECT 1")
	require.NoError(t, err)
}

func TestPollImmediateTerminalDoesNotCallAPI(t *testing.T) {
	c, _ := testClient(t)
	// No GetStatement expectation: a terminal statement must not be polled.
	s, err := c.Poll(t.Context(), newStatement(succeededResp(nil, nil)))
	require.NoError(t, err)
	assert.Equal(t, sql.StatementStateSucceeded, s.State)
}

func TestPollContextCancellationDoesNotCancelServerSide(t *testing.T) {
	c, api := testClient(t)
	_ = api // no CancelExecution expectation: Poll must not cancel server-side.

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := c.Poll(ctx, newStatement(statusResp(sql.StatementStatePending)))
	require.ErrorIs(t, err, context.Canceled)
}

func TestPollWrapsGetError(t *testing.T) {
	c, api := testClient(t)
	api.EXPECT().GetStatementByStatementId(mock.Anything, "stmt-1").
		Return(nil, errors.New("boom")).Once()

	_, err := c.Poll(t.Context(), newStatement(statusResp(sql.StatementStatePending)))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "poll statement stmt-1")
	assert.Contains(t, err.Error(), "boom")
}

func TestPollGetErrorAfterCancellationReturnsContextErr(t *testing.T) {
	api := mocksql.NewMockStatementExecutionInterface(t)
	c := New(api, "wh-1", WithPollInterval(time.Millisecond, time.Millisecond))

	ctx, cancel := context.WithCancel(t.Context())
	// Simulate the context being canceled while the GET is in flight: the call
	// fails, but Poll must surface the context error, not the transport error.
	api.EXPECT().GetStatementByStatementId(mock.Anything, "stmt-1").
		RunAndReturn(func(context.Context, string) (*sql.StatementResponse, error) {
			cancel()
			return nil, errors.New("canceled mid-flight")
		}).Once()

	_, err := c.Poll(ctx, newStatement(statusResp(sql.StatementStatePending)))
	require.ErrorIs(t, err, context.Canceled)
}

func TestExecuteReturnsPollError(t *testing.T) {
	c, api := testClient(t)
	api.EXPECT().ExecuteStatement(mock.Anything, mock.Anything).
		Return(statusResp(sql.StatementStatePending), nil).Once()
	api.EXPECT().GetStatementByStatementId(mock.Anything, "stmt-1").
		Return(nil, errors.New("boom")).Once()

	_, err := c.Execute(t.Context(), "SELECT 1")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "poll statement stmt-1")
}

func TestResultsPaginatesChunks(t *testing.T) {
	c, api := testClient(t)
	resp := succeededResp([]string{"n"}, [][]string{{"0"}})
	resp.Manifest.TotalChunkCount = 3
	api.EXPECT().GetStatementResultChunkNByStatementIdAndChunkIndex(mock.Anything, "stmt-1", 1).
		Return(&sql.ResultData{DataArray: [][]string{{"1"}}}, nil).Once()
	api.EXPECT().GetStatementResultChunkNByStatementIdAndChunkIndex(mock.Anything, "stmt-1", 2).
		Return(&sql.ResultData{DataArray: [][]string{{"2"}}}, nil).Once()

	r, err := c.Results(t.Context(), newStatement(resp))
	require.NoError(t, err)
	assert.Equal(t, []string{"n"}, r.Columns)
	assert.Equal(t, [][]string{{"0"}, {"1"}, {"2"}}, r.Rows)
}

func TestResultsChunkFetchError(t *testing.T) {
	c, api := testClient(t)
	resp := succeededResp([]string{"n"}, [][]string{{"0"}})
	resp.Manifest.TotalChunkCount = 2
	api.EXPECT().GetStatementResultChunkNByStatementIdAndChunkIndex(mock.Anything, "stmt-1", 1).
		Return(nil, errors.New("throttled")).Once()

	_, err := c.Results(t.Context(), newStatement(resp))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "fetch result chunk 1 of statement stmt-1")
	assert.Contains(t, err.Error(), "throttled")
}

func TestResultsNoResultBlock(t *testing.T) {
	c, _ := testClient(t)
	r, err := c.Results(t.Context(), newStatement(statusResp(sql.StatementStateSucceeded)))
	require.NoError(t, err)
	assert.Nil(t, r.Columns)
	assert.Nil(t, r.Rows)
}

func TestGet(t *testing.T) {
	c, api := testClient(t)
	api.EXPECT().GetStatementByStatementId(mock.Anything, "stmt-9").
		Return(statusResp(sql.StatementStateRunning), nil).Once()

	s, err := c.Get(t.Context(), "stmt-9")
	require.NoError(t, err)
	assert.Equal(t, sql.StatementStateRunning, s.State)
}

func TestGetWrapsError(t *testing.T) {
	c, api := testClient(t)
	api.EXPECT().GetStatementByStatementId(mock.Anything, "stmt-9").
		Return(nil, errors.New("nope")).Once()

	_, err := c.Get(t.Context(), "stmt-9")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "get statement stmt-9")
}

func TestCancel(t *testing.T) {
	c, api := testClient(t)
	api.EXPECT().CancelExecution(mock.Anything, sql.CancelExecutionRequest{StatementId: "stmt-1"}).
		Return(nil).Once()
	require.NoError(t, c.Cancel(t.Context(), "stmt-1"))
}

func TestCancelWrapsError(t *testing.T) {
	c, api := testClient(t)
	api.EXPECT().CancelExecution(mock.Anything, mock.Anything).Return(errors.New("gone")).Once()
	err := c.Cancel(t.Context(), "stmt-1")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "cancel statement stmt-1")
	assert.Contains(t, err.Error(), "gone")
}

func TestStatementErr(t *testing.T) {
	tests := []struct {
		name         string
		resp         *sql.StatementResponse
		wantErr      bool
		wantCode     sql.ServiceErrorCode
		wantSQLState string
		wantMsg      string
	}{
		{name: "succeeded", resp: statusResp(sql.StatementStateSucceeded)},
		{name: "pending", resp: statusResp(sql.StatementStatePending)},
		{name: "running", resp: statusResp(sql.StatementStateRunning)},
		{
			name: "failed with service error",
			resp: &sql.StatementResponse{Status: &sql.StatementStatus{
				State:    sql.StatementStateFailed,
				SqlState: "42P01",
				Error:    &sql.ServiceError{ErrorCode: sql.ServiceErrorCodeBadRequest, Message: "bad"},
			}},
			wantErr:      true,
			wantCode:     sql.ServiceErrorCodeBadRequest,
			wantSQLState: "42P01",
			wantMsg:      "bad",
		},
		{
			name:    "canceled without error object",
			resp:    statusResp(sql.StatementStateCanceled),
			wantErr: true,
			wantMsg: "statement reached terminal state CANCELED",
		},
		{
			name:    "nil status",
			resp:    &sql.StatementResponse{},
			wantErr: true,
			wantMsg: "statement response had no status",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := newStatement(tt.resp).Err()
			if !tt.wantErr {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			var se *StatementError
			require.ErrorAs(t, err, &se)
			assert.Equal(t, tt.wantCode, se.Code)
			assert.Equal(t, tt.wantSQLState, se.SQLState)
			assert.Equal(t, tt.wantMsg, se.Message)
		})
	}
}

func TestStatementErrorError(t *testing.T) {
	withCode := &StatementError{Code: sql.ServiceErrorCodeBadRequest, Message: "bad"}
	assert.Equal(t, "statement failed: BAD_REQUEST: bad", withCode.Error())

	noCode := &StatementError{State: sql.StatementStateCanceled, Message: "statement reached terminal state CANCELED"}
	assert.Equal(t, "statement reached terminal state CANCELED", noCode.Error())
}

func TestStatementColumns(t *testing.T) {
	assert.Equal(t, []string{"a", "b"}, newStatement(succeededResp([]string{"a", "b"}, nil)).Columns())
	// No manifest (e.g. a DDL response): no columns.
	assert.Nil(t, newStatement(statusResp(sql.StatementStateSucceeded)).Columns())
}

// apiErrorResponse returns a Statement Execution API error response.
func apiErrorResponse(statusCode int, errorCode, message string) testserver.Response {
	return testserver.Response{
		StatusCode: statusCode,
		Body: map[string]string{
			"error_code": errorCode,
			"message":    message,
		},
	}
}

// multiChunkResponse returns a SUCCEEDED statement whose manifest reports a
// second result chunk, so Results fetches it.
func multiChunkResponse(testserver.Request) any {
	return sql.StatementResponse{
		StatementId: "stmt-1",
		Status:      &sql.StatementStatus{State: sql.StatementStateSucceeded},
		Manifest: &sql.ResultManifest{
			Schema:          &sql.ResultSchema{Columns: []sql.ColumnInfo{{Name: "a"}}},
			TotalChunkCount: 2,
		},
		Result: &sql.ResultData{DataArray: [][]string{{"1"}}},
	}
}

// pendingResponse returns a PENDING statement, so Execute polls it.
func pendingResponse(testserver.Request) any {
	return sql.StatementResponse{
		StatementId: "stmt-1",
		Status:      &sql.StatementStatus{State: sql.StatementStatePending},
	}
}

// TestNotFoundIsNotMissing runs the client over HTTP, so the SDK decodes the
// responses into API errors the way it does against a real workspace.
func TestNotFoundIsNotMissing(t *testing.T) {
	notFound := func(message string) testserver.HandlerFunc {
		return func(testserver.Request) any {
			return apiErrorResponse(404, "RESOURCE_DOES_NOT_EXIST", message)
		}
	}
	for _, tc := range []struct {
		name    string
		execute testserver.HandlerFunc
		get     testserver.HandlerFunc
		chunk   testserver.HandlerFunc
		cancel  testserver.HandlerFunc
		run     func(context.Context, *Client) error
		wantErr string
	}{
		{
			name:    "execute on missing warehouse",
			execute: notFound("No warehouse found"),
			run: func(ctx context.Context, c *Client) error {
				_, err := c.Execute(ctx, "SELECT 1")
				return err
			},
			wantErr: `SQL warehouse "wh-404" not found: No warehouse found`,
		},
		{
			name:    "submit on missing warehouse",
			execute: notFound("No warehouse found"),
			run: func(ctx context.Context, c *Client) error {
				_, err := c.Submit(ctx, "SELECT 1")
				return err
			},
			wantErr: `SQL warehouse "wh-404" not found: No warehouse found`,
		},
		{
			name:    "poll on expired statement",
			execute: pendingResponse,
			get:     notFound("Statement expired"),
			run: func(ctx context.Context, c *Client) error {
				_, err := c.Execute(ctx, "SELECT 1")
				return err
			},
			wantErr: `SQL statement "stmt-1" expired or not found: Statement expired`,
		},
		{
			name: "get on expired statement",
			get:  notFound("Statement expired"),
			run: func(ctx context.Context, c *Client) error {
				_, err := c.Get(ctx, "stmt-1")
				return err
			},
			wantErr: `SQL statement "stmt-1" expired or not found: Statement expired`,
		},
		{
			name:    "result chunk of expired statement",
			execute: multiChunkResponse,
			chunk:   notFound("Statement expired"),
			run: func(ctx context.Context, c *Client) error {
				_, err := c.Execute(ctx, "SELECT 1")
				return err
			},
			wantErr: `SQL statement "stmt-1" expired or not found: Statement expired`,
		},
		{
			name:   "cancel on expired statement",
			cancel: notFound("Statement expired"),
			run: func(ctx context.Context, c *Client) error {
				return c.Cancel(ctx, "stmt-1")
			},
			wantErr: `SQL statement "stmt-1" expired or not found: Statement expired`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := testserver.New(t)
			if tc.execute != nil {
				server.Handle("POST", "/api/2.0/sql/statements", tc.execute)
			}
			if tc.get != nil {
				server.Handle("GET", "/api/2.0/sql/statements/{statement_id}", tc.get)
			}
			if tc.chunk != nil {
				server.Handle("GET", "/api/2.0/sql/statements/{statement_id}/result/chunks/{chunk_index}", tc.chunk)
			}
			if tc.cancel != nil {
				server.Handle("POST", "/api/2.0/sql/statements/{statement_id}/cancel", tc.cancel)
			}
			w, err := databricks.NewWorkspaceClient(&databricks.Config{
				Host:  server.URL,
				Token: "token",
			})
			require.NoError(t, err)
			c := New(w.StatementExecution, "wh-404", WithPollInterval(time.Millisecond, time.Millisecond))

			err = tc.run(t.Context(), c)
			require.EqualError(t, err, tc.wantErr)
			assert.False(t, apierr.IsMissing(err))
			_, ok := errors.AsType[*apierr.APIError](err)
			assert.False(t, ok)
		})
	}
}

func TestOtherAPIErrorsStayWrapped(t *testing.T) {
	server := testserver.New(t)
	server.Handle("POST", "/api/2.0/sql/statements", func(testserver.Request) any {
		return apiErrorResponse(403, "PERMISSION_DENIED", "no access to warehouse")
	})
	w, err := databricks.NewWorkspaceClient(&databricks.Config{
		Host:  server.URL,
		Token: "token",
	})
	require.NoError(t, err)

	_, err = New(w.StatementExecution, "wh-1").Execute(t.Context(), "SELECT 1")
	require.ErrorIs(t, err, apierr.ErrPermissionDenied)
	assert.ErrorContains(t, err, "execute statement: no access to warehouse")
}
