package testserver_test

import (
	"testing"

	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/cli/libs/testserver/testsql"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/dashboards"
	"github.com/databricks/databricks-sdk-go/service/sql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func genieTestSpace(
	t *testing.T, server *testserver.Server,
) (*databricks.WorkspaceClient, string) {
	t.Helper()
	testserver.AddDefaultHandlers(server)
	w, err := databricks.NewWorkspaceClient(&databricks.Config{
		Host:  server.URL,
		Token: "testtoken",
	})
	require.NoError(t, err)
	space, err := w.Genie.CreateSpace(t.Context(), dashboards.GenieCreateSpaceRequest{
		WarehouseId: testserver.TestDefaultWarehouseId,
		SerializedSpace: `{
			"instructions": {"example_question_sqls": [
				{"question":["Sales?"], "sql":["SELECT sales"]}
			]},
			"benchmarks": {"questions": [
				{"id":"sales", "question":["Sales?"], "answer":[{"content":["SELECT 7"]}]},
				{"id":"other", "question":["Other?"], "answer":[{"content":["SELECT 1"]}]}
			]}
		}`,
	})
	require.NoError(t, err)
	return w, space.SpaceId
}

func startGenieQuery(
	t *testing.T, result testsql.Result,
) (*databricks.WorkspaceClient, *dashboards.GenieMessage) {
	t.Helper()
	server := testserver.New(t)
	server.HandleSQL("SELECT sales", func(testsql.Request) testsql.Result {
		return result
	})
	w, space := genieTestSpace(t, server)
	start, err := w.Genie.StartConversation(t.Context(),
		dashboards.GenieStartConversationMessageRequest{
			SpaceId: space,
			Content: "Sales?",
		})
	require.NoError(t, err)
	m := start.Response.Message
	require.NotNil(t, m)
	require.Len(t, m.Attachments, 1)
	require.NotNil(t, m.Attachments[0].Query)
	return w, m
}

func TestGenieMessagePollsAndCountsAllChunks(t *testing.T) {
	w, start := startGenieQuery(t, testsql.Result{
		Rows:   [][]string{{"7"}, {"2"}, {"4"}, {"1"}},
		Chunks: 2,
		Polls:  1,
	})
	assert.Equal(t, dashboards.MessageStatusExecutingQuery, start.Status)
	req := dashboards.GenieGetConversationMessageRequest{
		SpaceId:        start.SpaceId,
		ConversationId: start.ConversationId,
		MessageId:      start.MessageId,
	}
	running, err := w.Genie.GetMessage(t.Context(), req)
	require.NoError(t, err)
	assert.Equal(t, dashboards.MessageStatusExecutingQuery, running.Status)
	done, err := w.Genie.GetMessage(t.Context(), req)
	require.NoError(t, err)
	assert.Equal(t, dashboards.MessageStatusCompleted, done.Status)
	require.Len(t, done.Attachments, 1)
	a := done.Attachments[0]
	require.NotNil(t, a.Query)
	require.NotNil(t, a.Query.QueryResultMetadata)
	assert.Equal(t, int64(4), a.Query.QueryResultMetadata.RowCount)
	assert.Equal(t, start.Attachments[0].Query.StatementId, a.Query.StatementId)
}

func TestGenieMessageReflectsCanceledStatement(t *testing.T) {
	w, start := startGenieQuery(t, testsql.Result{Polls: 1})
	err := w.StatementExecution.CancelExecution(t.Context(), sql.CancelExecutionRequest{
		StatementId: start.Attachments[0].Query.StatementId,
	})
	require.NoError(t, err)
	msg, err := w.Genie.GetMessage(t.Context(),
		dashboards.GenieGetConversationMessageRequest{
			SpaceId:        start.SpaceId,
			ConversationId: start.ConversationId,
			MessageId:      start.MessageId,
		})
	require.NoError(t, err)
	assert.Equal(t, dashboards.MessageStatusCancelled, msg.Status)
}

func TestGenieDownloadCountsAllChunks(t *testing.T) {
	w, start := startGenieQuery(t, testsql.Result{
		Rows:   [][]string{{"7"}, {"2"}},
		Chunks: 2,
	})
	a := start.Attachments[0]
	require.NotNil(t, a.Query.QueryResultMetadata)
	assert.Equal(t, int64(2), a.Query.QueryResultMetadata.RowCount)
	download, err := w.Genie.GenerateDownloadFullQueryResult(t.Context(),
		dashboards.GenieGenerateDownloadFullQueryResultRequest{
			SpaceId:        start.SpaceId,
			ConversationId: start.ConversationId,
			MessageId:      start.MessageId,
			AttachmentId:   a.AttachmentId,
		})
	require.NoError(t, err)
	result, err := w.Genie.GetDownloadFullQueryResult(t.Context(),
		dashboards.GenieGetDownloadFullQueryResultRequest{
			SpaceId:             start.SpaceId,
			ConversationId:      start.ConversationId,
			MessageId:           start.MessageId,
			AttachmentId:        a.AttachmentId,
			DownloadId:          download.DownloadId,
			DownloadIdSignature: download.DownloadIdSignature,
		})
	require.NoError(t, err)
	require.NotNil(t, result.StatementResponse)
	require.NotNil(t, result.StatementResponse.Result)
	links := result.StatementResponse.Result.ExternalLinks
	require.Len(t, links, 1)
	assert.Equal(t, int64(2), links[0].RowCount)
}

func TestGenieEvaluationCountsFailuresAndComparesAllChunks(t *testing.T) {
	server := testserver.New(t)
	// The first chunks match, but the last row differs.
	server.HandleSQL("SELECT sales", func(testsql.Request) testsql.Result {
		return testsql.Result{Rows: [][]string{{"7"}, {"2"}}, Chunks: 2}
	})
	server.HandleSQL("SELECT 7", func(testsql.Request) testsql.Result {
		return testsql.Result{Rows: [][]string{{"7"}, {"1"}}, Chunks: 2}
	})
	w, space := genieTestSpace(t, server)
	api := w.Genie
	ctx := t.Context()
	run, err := api.GenieCreateEvalRun(ctx, dashboards.GenieCreateEvalRunRequest{
		SpaceId: space,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(2), run.NumDone)
	assert.Zero(t, run.NumCorrect)
	results, err := api.GenieListEvalResults(ctx, dashboards.GenieListEvalResultsRequest{
		SpaceId:   space,
		EvalRunId: run.EvalRunId,
	})
	require.NoError(t, err)
	require.Len(t, results.EvalResults, 2)
	// The second benchmark question has no matching example SQL.
	assert.Equal(t, dashboards.EvaluationStatusTypeEvaluationFailed,
		results.EvalResults[1].Status)
	details, err := api.GenieGetEvalResultDetails(ctx,
		dashboards.GenieGetEvalResultDetailsRequest{
			SpaceId:   space,
			EvalRunId: run.EvalRunId,
			ResultId:  results.EvalResults[0].ResultId,
		})
	require.NoError(t, err)
	assert.Equal(t, dashboards.GenieEvalAssessmentBad, details.Assessment)
}
