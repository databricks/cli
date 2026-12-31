package testserver

import (
	"net/url"
	"testing"

	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// grantsTestWorkspace returns a fake workspace with schema main.default and grants on
// catalog main, on the schema and on tables main.default.trips and main.default.others in
// it, so a test can check that a sibling's grants stay out.
func grantsTestWorkspace(t *testing.T) *FakeWorkspace {
	t.Helper()
	workspace := NewFakeWorkspace("http://test", "dbapi123")
	require.Equal(t, 0, workspace.CatalogsCreate(Request{Body: []byte(`{"name": "main"}`)}).StatusCode)
	require.Equal(t, 0, workspace.SchemasCreate(Request{Body: []byte(`{"name": "default", "catalog_name": "main"}`)}).StatusCode)
	grants := map[[2]string]string{
		{"catalog", "main"}:              `{"changes": [{"principal": "alice", "add": ["USE_CATALOG"]}]}`,
		{"schema", "main.default"}:       `{"changes": [{"principal": "alice", "add": ["USE_SCHEMA"]}]}`,
		{"table", "main.default.trips"}:  `{"changes": [{"principal": "alice", "add": ["SELECT"]}, {"principal": "bob", "add": ["MODIFY"]}]}`,
		{"table", "main.default.others"}: `{"changes": [{"principal": "carol", "add": ["SELECT"]}]}`,
	}
	for securable, body := range grants {
		response := workspace.GrantsUpdate(Request{Body: []byte(body)}, securable[0], securable[1])
		require.Equal(t, 0, response.StatusCode)
	}
	return workspace
}

// grantsTestListEffective calls the list-effective handler with the given query string.
func grantsTestListEffective(t *testing.T, workspace *FakeWorkspace, securableType, fullName, rawQuery string) Response {
	t.Helper()
	u, err := url.Parse("/api/2.1/unity-catalog/effective-privilege-assignments/" + securableType + "/" + fullName + "?" + rawQuery)
	require.NoError(t, err)
	return workspace.GrantsListEffective(Request{URL: u}, securableType, fullName)
}

func TestGrantsListEffectiveInheritsFromSchemaAndCatalog(t *testing.T) {
	workspace := grantsTestWorkspace(t)

	trips := "main.default.trips"
	response := grantsTestListEffective(t, workspace, "table", trips, "principal=alice")
	require.Equal(t, 0, response.StatusCode)
	assert.Equal(t, catalog.ListEffectivePrivilegeAssignmentsResponse{
		EffectivePrivilegeAssignments: []catalog.EffectivePrivilegeAssignment{
			{
				Principal: "alice",
				Privileges: []catalog.EffectivePrivilege{
					{Privilege: catalog.PrivilegeSelect},
					{Privilege: catalog.PrivilegeUseSchema, InheritedFromType: catalog.SecurableTypeSchema, InheritedFromName: "main.default"},
					{Privilege: catalog.PrivilegeUseCatalog, InheritedFromType: catalog.SecurableTypeCatalog, InheritedFromName: "main"},
				},
			},
		},
	}, response.Body)

	response = grantsTestListEffective(t, workspace, "schema", "main.default", "")
	require.Equal(t, 0, response.StatusCode)
	assert.Equal(t, catalog.ListEffectivePrivilegeAssignmentsResponse{
		EffectivePrivilegeAssignments: []catalog.EffectivePrivilegeAssignment{
			{
				Principal: "alice",
				Privileges: []catalog.EffectivePrivilege{
					{Privilege: catalog.PrivilegeUseSchema},
					{Privilege: catalog.PrivilegeUseCatalog, InheritedFromType: catalog.SecurableTypeCatalog, InheritedFromName: "main"},
				},
			},
		},
	}, response.Body)
}

func TestGrantsListEffectiveFiltersByPrincipalAndPages(t *testing.T) {
	workspace := grantsTestWorkspace(t)

	response := grantsTestListEffective(t, workspace, "table", "main.default.trips", "principal=bob")
	require.Equal(t, 0, response.StatusCode)
	body, ok := response.Body.(catalog.ListEffectivePrivilegeAssignmentsResponse)
	require.True(t, ok)
	require.Len(t, body.EffectivePrivilegeAssignments, 1)
	assert.Equal(t, "bob", body.EffectivePrivilegeAssignments[0].Principal)

	// The server's page length of one assignment caps the page size a request asks for.
	trips := "main.default.trips"
	response = grantsTestListEffective(t, workspace, "table", trips, "page_size=150")
	require.Equal(t, 0, response.StatusCode)
	body, ok = response.Body.(catalog.ListEffectivePrivilegeAssignmentsResponse)
	require.True(t, ok)
	require.Len(t, body.EffectivePrivilegeAssignments, 1)
	assert.Equal(t, "alice", body.EffectivePrivilegeAssignments[0].Principal)
	assert.Equal(t, "1", body.NextPageToken)

	nextPage := "page_size=150&page_token=1"
	response = grantsTestListEffective(t, workspace, "table", trips, nextPage)
	require.Equal(t, 0, response.StatusCode)
	bobModifies := []catalog.EffectivePrivilege{{Privilege: catalog.PrivilegeModify}}
	assert.Equal(t, catalog.ListEffectivePrivilegeAssignmentsResponse{
		EffectivePrivilegeAssignments: []catalog.EffectivePrivilegeAssignment{
			{Principal: "bob", Privileges: bobModifies},
		},
	}, response.Body)
}

func TestGrantsListEffectiveRejectsAShortPage(t *testing.T) {
	workspace := grantsTestWorkspace(t)

	for _, pageSize := range []string{"-1", "1", "149"} {
		response := grantsTestListEffective(t, workspace, "table", "main.default.trips", "page_size="+pageSize)
		assert.Equal(t, 400, response.StatusCode, pageSize)
		assert.Equal(t, map[string]string{
			"error_code": "INVALID_PARAMETER_VALUE",
			"message":    "page_size must be 0 or at least 150",
		}, response.Body, pageSize)
	}
	for _, pageSize := range []string{"0", "150"} {
		response := grantsTestListEffective(t, workspace, "table", "main.default.trips", "page_size="+pageSize)
		assert.Equal(t, 0, response.StatusCode, pageSize)
	}
}

func TestGrantsListEffectiveOfMissingCatalogOrSchema(t *testing.T) {
	workspace := grantsTestWorkspace(t)

	response := grantsTestListEffective(t, workspace, "schema", "main.missing", "")
	assert.Equal(t, 404, response.StatusCode)
	assert.Equal(t, map[string]string{
		"error_code": "SCHEMA_DOES_NOT_EXIST",
		"message":    "Schema 'main.missing' does not exist.",
	}, response.Body)

	response = grantsTestListEffective(t, workspace, "catalog", "missing", "")
	assert.Equal(t, 404, response.StatusCode)
	assert.Equal(t, map[string]string{
		"error_code": "CATALOG_DOES_NOT_EXIST",
		"message":    "Catalog 'missing' does not exist.",
	}, response.Body)
}

func TestGrantsOfMcpServiceFollowSchemaRenameAndDelete(t *testing.T) {
	workspace := grantsTestWorkspace(t)
	created := workspace.McpServicesCreate(Request{
		URL:  &url.URL{RawQuery: "parent=schemas/main.default&mcp_service_id=svc"},
		Body: []byte(`{}`),
	})
	require.Zero(t, created.StatusCode)
	granted := workspace.GrantsUpdate(Request{Body: []byte(`{"changes": [{"principal": "alice", "add": ["EXECUTE"]}]}`)}, "mcp_service", "main.default.svc")
	require.Zero(t, granted.StatusCode)

	renamed := workspace.SchemasUpdate(Request{Body: []byte(`{"new_name": "renamed"}`)}, "main.default")
	require.Zero(t, renamed.StatusCode)
	assert.NotContains(t, workspace.Grants, grantsKey("mcp_service", "main.default.svc"))
	assert.Contains(t, workspace.Grants, grantsKey("mcp_service", "main.renamed.svc"))

	deleted := workspace.SchemasDelete(Request{URL: &url.URL{RawQuery: "force=true"}}, "main.renamed")
	require.Zero(t, deleted.StatusCode)
	assert.NotContains(t, workspace.Grants, grantsKey("mcp_service", "main.renamed.svc"))
}
