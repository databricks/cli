package testserver

import (
	"fmt"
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

	response := grantsTestListEffective(t, workspace, "table", "main.default.trips", "")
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
			{
				Principal:  "bob",
				Privileges: []catalog.EffectivePrivilege{{Privilege: catalog.PrivilegeModify}},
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

	// UC pages by at least 150 assignments, so 149 more principals make a second page.
	for i := range 149 {
		change := fmt.Sprintf(`{"changes": [{"principal": "user%03d", "add": ["SELECT"]}]}`, i)
		require.Equal(t, 0, workspace.GrantsUpdate(Request{Body: []byte(change)}, "table", "main.default.trips").StatusCode)
	}

	response = grantsTestListEffective(t, workspace, "table", "main.default.trips", "page_size=150")
	require.Equal(t, 0, response.StatusCode)
	body, ok = response.Body.(catalog.ListEffectivePrivilegeAssignmentsResponse)
	require.True(t, ok)
	require.Len(t, body.EffectivePrivilegeAssignments, 150)
	assert.Equal(t, "alice", body.EffectivePrivilegeAssignments[0].Principal)
	assert.Equal(t, "150", body.NextPageToken)

	response = grantsTestListEffective(t, workspace, "table", "main.default.trips", "page_size=150&page_token=150")
	require.Equal(t, 0, response.StatusCode)
	body, ok = response.Body.(catalog.ListEffectivePrivilegeAssignmentsResponse)
	require.True(t, ok)
	require.Len(t, body.EffectivePrivilegeAssignments, 1)
	assert.Equal(t, "user148", body.EffectivePrivilegeAssignments[0].Principal)
	assert.Empty(t, body.NextPageToken)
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
	assert.Equal(t, map[string]string{"message": "Schema 'main.missing' does not exist."}, response.Body)

	response = grantsTestListEffective(t, workspace, "catalog", "missing", "")
	assert.Equal(t, 404, response.StatusCode)
	assert.Equal(t, map[string]string{"message": "Catalog 'missing' does not exist."}, response.Body)
}
