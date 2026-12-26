package testserver

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strconv"

	"github.com/databricks/cli/libs/testserver/testsql"
	"github.com/databricks/databricks-sdk-go/service/sql"
)

// HandleSQL registers a matcher that runs fn when a submitted statement equals
// statement exactly (after trimming).
func (s *Server) HandleSQL(statement string, fn func(testsql.Request) testsql.Result) {
	s.sqlHandler.Handle(statement, fn)
}

// HandleSQLPattern registers a matcher that runs fn when re matches a submitted
// statement, passing the submatches through as Request.Match.
func (s *Server) HandleSQLPattern(re *regexp.Regexp, fn func(testsql.Request) testsql.Result) {
	s.sqlHandler.HandlePattern(re, fn)
}

// sqlExecuteStatement handles POST /api/2.0/sql/statements. A statement that
// terminates as FAILED comes back as HTTP 200 with state=FAILED; the engine
// builds that response and this HTTP layer is just transport.
func (s *Server) sqlExecuteStatement(req Request) any {
	var r sql.ExecuteStatementRequest
	if err := json.Unmarshal(req.Body, &r); err != nil {
		return Response{StatusCode: http.StatusBadRequest, Body: fmt.Sprintf("invalid execute statement request: %s", err)}
	}
	return s.sqlSubmit(r, r.WarehouseId)
}

// sqlSubmit submits the statement of r to the warehouse with the given ID, the one that
// the Statement Execution API v2 then finds the statement on.
func (s *Server) sqlSubmit(r sql.ExecuteStatementRequest, warehouseID string) *sql.StatementResponse {
	resp := s.sqlHandler.Submit(r.Statement, r.WaitTimeout, r.Parameters)
	s.sqlStatementWarehousesMu.Lock()
	s.sqlStatementWarehouses[resp.StatementId] = warehouseID
	s.sqlStatementWarehousesMu.Unlock()
	return resp
}

// sqlGetStatement handles GET /api/2.0/sql/statements/{statement_id}.
func (s *Server) sqlGetStatement(req Request) any {
	resp := s.sqlHandler.Get(req.Vars["statement_id"])
	if resp == nil {
		return Response{StatusCode: http.StatusNotFound}
	}
	return resp
}

// sqlGetStatementResultChunk handles GET
// /api/2.0/sql/statements/{statement_id}/result/chunks/{chunk_index}.
func (s *Server) sqlGetStatementResultChunk(req Request) any {
	idx, err := strconv.Atoi(req.Vars["chunk_index"])
	if err != nil {
		return Response{StatusCode: http.StatusBadRequest, Body: fmt.Sprintf("invalid chunk index: %s", err)}
	}
	data := s.sqlHandler.Chunk(req.Vars["statement_id"], idx)
	if data == nil {
		return Response{StatusCode: http.StatusNotFound}
	}
	return data
}

// sqlCancelStatement handles POST /api/2.0/sql/statements/{statement_id}/cancel.
func (s *Server) sqlCancelStatement(req Request) any {
	s.sqlHandler.Cancel(req.Vars["statement_id"])
	return map[string]any{}
}

// sqlExecuteStatementOnWarehouse handles POST
// /api/2.0/sql/warehouses/{warehouse_id}/statements, the Statement Execution API v2,
// which names the warehouse in its path, with the v1 handler.
func (s *Server) sqlExecuteStatementOnWarehouse(req Request) any {
	warehouseID := req.Vars["warehouse_id"]
	if !req.Workspace.sqlWarehouseExists(warehouseID) {
		return resourceNotFound[sql.GetWarehouseResponse](warehouseID)
	}
	// The v2 body has the fields of the v1 one, but the warehouse ID, which is in the path.
	var r sql.ExecuteStatementRequest
	if err := json.Unmarshal(req.Body, &r); err != nil {
		return Response{StatusCode: http.StatusBadRequest, Body: fmt.Sprintf("invalid execute statement request: %s", err)}
	}
	return s.sqlSubmit(r, warehouseID)
}

// sqlOnStatementWarehouse serves a route of the Statement Execution API v2 under
// /api/2.0/sql/warehouses/{warehouse_id}/statements/{statement_id} with the v1 handler,
// for a statement that the warehouse ran.
func (s *Server) sqlOnStatementWarehouse(handler func(Request) any) func(Request) any {
	return func(req Request) any {
		warehouseID := req.Vars["warehouse_id"]
		if !req.Workspace.sqlWarehouseExists(warehouseID) {
			return resourceNotFound[sql.GetWarehouseResponse](warehouseID)
		}
		s.sqlStatementWarehousesMu.Lock()
		statementWarehouse := s.sqlStatementWarehouses[req.Vars["statement_id"]]
		s.sqlStatementWarehousesMu.Unlock()
		if statementWarehouse != warehouseID {
			return Response{StatusCode: http.StatusNotFound}
		}
		return handler(req)
	}
}

func (s *FakeWorkspace) sqlWarehouseExists(id string) bool {
	defer s.LockUnlock()()
	_, ok := s.SqlWarehouses[id]
	return ok
}
