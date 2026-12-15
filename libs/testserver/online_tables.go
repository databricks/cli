package testserver

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/databricks/databricks-sdk-go/service/catalog"
)

func (s *FakeWorkspace) OnlineTablesCreate(req Request) Response {
	defer s.LockUnlock()()

	var table catalog.OnlineTable
	if err := json.Unmarshal(req.Body, &table); err != nil {
		return Response{
			Body:       fmt.Sprintf("internal error: %s", err),
			StatusCode: http.StatusInternalServerError,
		}
	}

	// The status and error code follow the other /api/2.0 services here, such as vector
	// search indexes. Neither they nor the message are verified against a real workspace.
	if _, exists := s.OnlineTables[table.Name]; exists {
		return Response{
			StatusCode: http.StatusConflict,
			Body: map[string]string{
				"error_code": "RESOURCE_ALREADY_EXISTS",
				"message":    fmt.Sprintf("Online table '%s' already exists", table.Name),
			},
		}
	}

	// A new online table is PROVISIONING until Unity Catalog has created it.
	table.UnityCatalogProvisioningState = catalog.ProvisioningInfoStateProvisioning
	s.OnlineTables[table.Name] = table

	return Response{Body: table}
}

func (s *FakeWorkspace) OnlineTablesGet(name string) Response {
	defer s.LockUnlock()()

	table, ok := s.OnlineTables[name]
	if !ok {
		return resourceNotFound[catalog.OnlineTable](name)
	}

	// A provisioning table reports PROVISIONING once, so a command that waits for ACTIVE
	// polls again.
	if table.UnityCatalogProvisioningState == catalog.ProvisioningInfoStateProvisioning {
		active := table
		active.UnityCatalogProvisioningState = catalog.ProvisioningInfoStateActive
		s.OnlineTables[name] = active
	}

	return Response{Body: table}
}
