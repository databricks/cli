package dresources

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResourceSchema_DoUpdate_WithUnsupportedForceSendFields(t *testing.T) {
	_, client := setupTestServerClient(t)

	adapter := (*ResourceSchema)(nil).New(client)
	ctx := t.Context()

	config := &SchemaState{
		CatalogName:     "main",
		Name:            "test_schema",
		Comment:         "original comment",
		Properties:      map[string]string{"key": "value"},
		StorageRoot:     "",
		ForceSendFields: nil,
		SchemaId:        "",
	}

	id, _, err := adapter.DoCreate(ctx, config)
	require.NoError(t, err)

	config.Comment = "updated comment"
	config.Properties = map[string]string{"key": "updated_value"}
	config.ForceSendFields = []string{
		"Comment",
		"Properties",
		"EnablePredictiveOptimization", // Unsupported - should be filtered out
		"NewName",                      // Unsupported - should be filtered out
		"Owner",                        // Unsupported - should be filtered out
	}

	_, err = adapter.DoUpdate(ctx, id, config, &PlanEntry{})
	require.NoError(t, err)

	result, err := adapter.DoRead(ctx, id)
	require.NoError(t, err)

	result.CreatedAt = 0
	result.UpdatedAt = 0
	result.SchemaId = ""

	resultJSON, err := json.Marshal(result)
	require.NoError(t, err)
	// browse_only is force-sent from create onwards, matching UC, which returns it on
	// every read including after an update.
	expected := `{
		"browse_only": false,
		"catalog_name": "main",
		"catalog_type": "MANAGED_CATALOG",
		"created_at": 0,
		"created_by": "tester@databricks.com",
		"comment": "updated comment",
		"effective_predictive_optimization_flag": {
			"inherited_from_name": "deco-uc-prod-isolated-aws-us-east-1",
			"inherited_from_type": "METASTORE",
			"value": "ENABLE"
		},
		"enable_predictive_optimization": "INHERIT",
		"properties": {"key": "updated_value"},
		"full_name": "main.test_schema",
		"metastore_id": "120efa64-9b68-46ba-be38-f319458430d2",
		"name": "test_schema",
		"owner": "tester@databricks.com",
		"updated_at": 0,
		"updated_by": "tester@databricks.com",
		"schema_id": ""
	}`
	assert.JSONEq(t, expected, string(resultJSON))
}

// schemaCreateScript plays the given responses, in order, to the schema create and get requests.
// A response is a catalog.SchemaInfo or a testserver.Response for an error.
type schemaCreateScript struct {
	creates []any
	gets    []any
	// currentUser is the deploying user the context carries; empty for none.
	currentUser string
	// name is the configured schema name; "s" if empty.
	name string

	createCount int
	getCount    int
	// getPaths are the full names the get requests asked for.
	getPaths []string
}

func (s *schemaCreateScript) createSchema(t *testing.T) (*catalog.SchemaInfo, error) {
	_, remote, err := s.createSchemaWithID(t)
	return remote, err
}

func (s *schemaCreateScript) createSchemaWithID(t *testing.T) (string, *catalog.SchemaInfo, error) {
	server := testserver.New(t)
	server.Handle("POST", "/api/2.1/unity-catalog/schemas", func(req testserver.Request) any {
		s.createCount++
		require.LessOrEqual(t, s.createCount, len(s.creates), "unexpected create request")
		return s.creates[s.createCount-1]
	})
	server.Handle("GET", "/api/2.1/unity-catalog/schemas/{full_name}", func(req testserver.Request) any {
		s.getCount++
		s.getPaths = append(s.getPaths, req.Vars["full_name"])
		require.LessOrEqual(t, s.getCount, len(s.gets), "unexpected get request")
		return s.gets[s.getCount-1]
	})
	server.Handle("GET", "/api/2.0/preview/scim/v2/Me", func(req testserver.Request) any {
		t.Error("recovery must take the deploying user from the context, not from the API")
		return testserver.TestUser
	})
	testserver.AddDefaultHandlers(server)
	client, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "testtoken"})
	require.NoError(t, err)

	ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
	if s.currentUser != "" {
		ctx = WithCurrentUser(ctx, s.currentUser)
	}
	name := s.name
	if name == "" {
		name = "s"
	}
	return createLikeDeploy[catalog.SchemaInfo](t, ctx, "schemas", client, &SchemaState{
		CatalogName: "main", Name: name,
	})
}

func testSchema(createdBy string) catalog.SchemaInfo {
	return catalog.SchemaInfo{CatalogName: "main", Name: "s", FullName: "main.s", CreatedBy: createdBy, CreatedAt: time.Now().UnixMilli()}
}

func TestSchemaCreateRecoveryRejectsSchemaOfAnotherUser(t *testing.T) {
	s := &schemaCreateScript{
		creates:     []any{featureTimeout},
		gets:        []any{testSchema("someone-else@example.com")},
		currentUser: testserver.TestUser.UserName,
	}
	_, err := s.createSchema(t)
	require.EqualError(t, err, "main.s exists but was created by someone-else@example.com, not by the deploying identity "+testserver.TestUser.UserName)
	requireStatus(t, err, 504)
	assert.Equal(t, 1, s.createCount)
}

func TestSchemaCreateRecoveryLooksAgainAfterSchemaAlreadyExists(t *testing.T) {
	notFound := featureError(404, "SCHEMA_DOES_NOT_EXIST", "Schema 'main.s' does not exist.")
	alreadyExists := featureError(400, "SCHEMA_ALREADY_EXISTS", "Schema 's' already exists")
	// The first request lands after the first lookup: the repeat is rejected because the schema
	// exists, and the next lookup finds it.
	s := &schemaCreateScript{
		creates:     []any{featureTimeout, alreadyExists},
		gets:        []any{notFound, testSchema(testserver.TestUser.UserName)},
		currentUser: testserver.TestUser.UserName,
	}
	remote, err := s.createSchema(t)
	require.NoError(t, err)
	assert.Equal(t, testserver.TestUser.UserName, remote.CreatedBy)
	assert.Equal(t, 2, s.createCount)
	assert.Equal(t, 2, s.getCount)
}

// Without the deploying user, a found schema cannot be told apart from another user's, so the
// deploy fails with the create error instead of taking the schema over.
func TestSchemaCreateRecoveryRequiresCurrentUser(t *testing.T) {
	// An empty created_by would match an empty user name if the missing user were not rejected.
	s := &schemaCreateScript{
		creates: []any{featureTimeout},
		gets:    []any{testSchema("")},
	}
	_, err := s.createSchema(t)
	requireStatus(t, err, 504)
	_, isRecoveryErr := errors.AsType[*recoveryError](err)
	assert.False(t, isRecoveryErr, "want the create error itself, got %v", err)
	assert.Equal(t, 1, s.createCount)
}

// UC lowercases names, so a schema configured with a mixed-case name is recorded under the
// lowercase full name a successful create returns, which the next plan reads it at.
func TestSchemaCreateRecoveryRecordsTheNameUCStores(t *testing.T) {
	s := &schemaCreateScript{
		creates:     []any{featureTimeout},
		gets:        []any{testSchema(testserver.TestUser.UserName)},
		currentUser: testserver.TestUser.UserName,
		name:        "S",
	}
	id, _, err := s.createSchemaWithID(t)
	require.NoError(t, err)
	assert.Equal(t, "main.s", id)
	// The lookup asks for the configured name, as the per-resource recovery did.
	assert.Equal(t, []string{"main.S"}, s.getPaths)
}
