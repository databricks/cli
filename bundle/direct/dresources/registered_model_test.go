package dresources

import (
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

// With DATABRICKS_BUNDLE_RESOURCE_MAX_WAIT=0, a new model's aliases are left to the next deploy:
// the version an alias points at may not exist yet, which fails the create when they are set.
func TestRegisteredModelDoCreateLeavesAliasesWithAZeroCap(t *testing.T) {
	for _, tt := range []struct {
		name        string
		zeroCap     bool
		wantAliases int
		wantErr     string
	}{
		{
			name:        "no cap",
			wantAliases: 1,
			wantErr:     "does not exist",
		},
		{
			name:        "zero cap",
			zeroCap:     true,
			wantAliases: 0,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			server := testserver.New(t)
			aliases := 0
			server.Handle("PUT", "/api/2.1/unity-catalog/models/{full_name}/aliases/{alias}", func(req testserver.Request) any {
				aliases++
				return req.Workspace.RegisteredModelsSetAlias(req, req.Vars["full_name"], req.Vars["alias"])
			})
			testserver.AddDefaultHandlers(server)
			client, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "testtoken"})
			require.NoError(t, err)
			r := (&ResourceRegisteredModel{}).New(client)

			ctx := t.Context()
			if tt.zeroCap {
				ctx = WithResourceMaxWait(ctx, 0)
			}
			config := &catalog.CreateRegisteredModelRequest{
				CatalogName: "main",
				SchemaName:  "default",
				Name:        "model",
				Aliases:     []catalog.RegisteredModelAlias{{AliasName: "champion", VersionNum: 1}},
			}
			_, _, err = r.DoCreate(ctx, config)
			if tt.wantErr != "" {
				assert.ErrorContains(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tt.wantAliases, aliases)
		})
	}
}

// A model found after a timed-out create gets its aliases, as one the create request made does.
func TestRegisteredModelCreateRecoverySetsAliases(t *testing.T) {
	server := testserver.New(t)
	creates, aliases := 0, 0
	server.Handle("POST", "/api/2.1/unity-catalog/models", func(req testserver.Request) any {
		creates++
		return featureTimeout
	})
	server.Handle("GET", "/api/2.1/unity-catalog/models/{full_name}", func(req testserver.Request) any {
		return catalog.RegisteredModelInfo{FullName: "main.default.model", CatalogName: "main", SchemaName: "default", Name: "model", CreatedAt: time.Now().UnixMilli(), CreatedBy: testserver.TestUser.UserName}
	})
	server.Handle("PUT", "/api/2.1/unity-catalog/models/{full_name}/aliases/{alias}", func(req testserver.Request) any {
		aliases++
		return catalog.RegisteredModelAlias{AliasName: req.Vars["alias"], VersionNum: 1}
	})
	testserver.AddDefaultHandlers(server)
	client, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "testtoken"})
	require.NoError(t, err)

	var steps []string
	ctx := WithCurrentUser(env.Set(t.Context(), retry.IntervalMsVariable, "1"), testserver.TestUser.UserName)
	ctx = WithProgress(ctx, func(id string, state any, step string) {
		steps = append(steps, id+": "+step)
	})
	id, _, err := createLikeDeploy[catalog.RegisteredModelInfo](t, ctx, "registered_models", client, &catalog.CreateRegisteredModelRequest{
		CatalogName: "main",
		SchemaName:  "default",
		Name:        "model",
		Aliases:     []catalog.RegisteredModelAlias{{AliasName: "champion", VersionNum: 1}},
	})

	require.NoError(t, err)
	assert.Equal(t, "main.default.model", id)
	assert.Equal(t, 1, creates)
	assert.Equal(t, 1, aliases)
	assert.Equal(t, []string{"main.default.model: setting its aliases"}, steps)
}
