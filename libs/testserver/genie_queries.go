package testserver

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/databricks/databricks-sdk-go/service/dashboards"
	"github.com/databricks/databricks-sdk-go/service/sql"
)

// The fake answers exact example questions with their configured SQL.
type genieConfig struct {
	Instructions struct {
		Examples []struct {
			Question []string `json:"question"`
			SQL      []string `json:"sql"`
		} `json:"example_question_sqls"`
	} `json:"instructions"`
	Benchmarks struct {
		Questions []struct {
			ID       string   `json:"id"`
			Question []string `json:"question"`
			Answer   []struct {
				Content []string `json:"content"`
			} `json:"answer"`
		} `json:"questions"`
	} `json:"benchmarks"`
}

func (space *fakeGenieSpace) config() (genieConfig, error) {
	var config genieConfig
	err := json.Unmarshal([]byte(space.SerializedSpace), &config)
	return config, err
}

func (c genieConfig) query(question string) string {
	for _, example := range c.Instructions.Examples {
		if strings.Join(example.Question, "") == question {
			return strings.Join(example.SQL, "")
		}
	}
	return ""
}

// Only the first chunk is inline. Genie needs the complete result for
// row counts and scoring, without changing the Statement API response.
func (s *Server) genieRows(statement *sql.StatementResponse) [][]string {
	rows := slices.Clip(statement.Result.DataArray)
	for i := 1; i < statement.Manifest.TotalChunkCount; i++ {
		chunk := s.sqlHandler.Chunk(statement.StatementId, i)
		rows = append(rows, chunk.DataArray...)
	}
	return rows
}

func (s *Server) runGenieQuery(
	space *fakeGenieSpace, m *genieMessage, id, query string,
) *sql.StatementResponse {
	statement := s.sqlSubmit(sql.ExecuteStatementRequest{
		Statement: query,
	}, space.WarehouseId)
	s.setGenieQueryResult(m, id, query, statement)
	return statement
}

func (s *Server) setGenieQueryResult(
	m *genieMessage, id, query string, statement *sql.StatementResponse,
) {
	attachment := dashboards.GenieQueryAttachment{
		Query:       query,
		StatementId: statement.StatementId,
	}
	switch statement.Status.State {
	case sql.StatementStateSucceeded:
		m.Status = dashboards.MessageStatusCompleted
		attachment.QueryResultMetadata = &dashboards.GenieResultMetadata{
			RowCount: int64(len(s.genieRows(statement))),
		}
	case sql.StatementStateFailed:
		m.Status = dashboards.MessageStatusFailed
	case sql.StatementStateCanceled:
		m.Status = dashboards.MessageStatusCancelled
	default:
		m.Status = dashboards.MessageStatusExecutingQuery
	}
	m.Attachments = []dashboards.GenieAttachment{{AttachmentId: id, Query: &attachment}}
}

func (s *Server) pollGenieQuery(
	m *genieMessage, a *dashboards.GenieAttachment,
) *sql.StatementResponse {
	statement := s.sqlHandler.Get(a.Query.StatementId)
	if m.Status == dashboards.MessageStatusExecutingQuery {
		s.setGenieQueryResult(m, a.AttachmentId, a.Query.Query, statement)
	}
	return statement
}

// The deprecated message routes omit the ID and address the first query.
func (r genieRequest) queryAttachment() *dashboards.GenieAttachment {
	id := r.Vars["attachment_id"]
	for i, a := range r.message.Attachments {
		if a.Query != nil && (id == "" || id == a.AttachmentId) {
			return &r.message.Attachments[i]
		}
	}
	return nil
}

func (s *Server) genieExecuteQuery(r genieRequest) any {
	a := r.queryAttachment()
	if a == nil {
		return genieNotFound("query attachment")
	}
	result := s.runGenieQuery(r.space, r.message, a.AttachmentId, a.Query.Query)
	return dashboards.GenieGetMessageQueryResultResponse{StatementResponse: result}
}

func (s *Server) genieQueryResult(r genieRequest) any {
	a := r.queryAttachment()
	if a == nil {
		return genieNotFound("query attachment")
	}
	return dashboards.GenieGetMessageQueryResultResponse{
		StatementResponse: s.pollGenieQuery(r.message, a),
	}
}

type genieDownload struct {
	signature   string
	statementID string
}

func (s *Server) genieGenerateDownload(r genieRequest) any {
	a := r.queryAttachment()
	if a == nil {
		return genieNotFound("query attachment")
	}
	// A download runs independently of the statement behind the inline result.
	statement := s.sqlSubmit(sql.ExecuteStatementRequest{
		Statement:   a.Query.Query,
		WaitTimeout: "0s",
	}, r.space.WarehouseId)
	id, signature := r.Workspace.nextDashboardID(), r.Workspace.nextUUID()
	if r.message.downloads == nil {
		r.message.downloads = make(map[string]genieDownload)
	}
	r.message.downloads[id] = genieDownload{
		statementID: statement.StatementId,
		signature:   signature,
	}
	return dashboards.GenieGenerateDownloadFullQueryResultResponse{
		DownloadId:          id,
		DownloadIdSignature: signature,
	}
}

func (s *Server) genieGetDownload(r genieRequest) any {
	id := r.Vars["download_id"]
	download, ok := r.message.downloads[id]
	if !ok || r.queryAttachment() == nil {
		return genieNotFound("download")
	}
	if r.URL.Query().Get("download_id_signature") != download.signature {
		return genieInvalid("Invalid download signature")
	}
	statement := s.sqlHandler.Get(download.statementID)
	if statement.Status.State == sql.StatementStateSucceeded {
		statement.Result = &sql.ResultData{
			ExternalLinks: []sql.ExternalLink{{
				ExternalLink: "https://storage.test/genie/" + id,
				RowCount:     int64(len(s.genieRows(statement))),
			}},
		}
	}
	return dashboards.GenieGetDownloadFullQueryResultResponse{
		StatementResponse: statement,
	}
}
