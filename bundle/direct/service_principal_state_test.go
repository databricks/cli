package direct

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/bundle/direct/dstate"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/yamlloader"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/stretchr/testify/require"
)

func TestServicePrincipalGeneratedIDResolvesFromState(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	client, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "testtoken"})
	require.NoError(t, err)
	adapter, err := dresources.NewAdapter((*dresources.ResourceServicePrincipal)(nil), "service_principals", client)
	require.NoError(t, err)

	var db dstate.DeploymentState
	statePath := filepath.Join(t.TempDir(), "resources.json")
	require.NoError(t, db.Open(t.Context(), statePath, dstate.WritingFile, dstate.WithRecovery(true), dstate.OpenDmsArgs{}))
	key := "resources.service_principals.sp1"
	unit := &DeploymentUnit{ResourceKey: key, Adapter: adapter, MaxWait: maxWaitUnset}
	require.NoError(t, unit.Create(t.Context(), &db, &resources.ServicePrincipalConfig{DisplayName: "sp"}))
	id := db.GetResourceID(key)
	remote, err := client.ServicePrincipalsV2.Get(t.Context(), iam.GetServicePrincipalRequest{Id: id})
	require.NoError(t, err)
	require.NotEmpty(t, remote.ApplicationId)
	_, err = db.Finalize(t.Context())
	require.NoError(t, err)

	var deployment DeploymentBundle
	require.NoError(t, deployment.StateDB.Open(t.Context(), statePath, dstate.ReadingFile, dstate.WithRecovery(false), dstate.OpenDmsArgs{}))
	entry, ok := deployment.StateDB.GetResourceEntry(key)
	require.True(t, ok)
	var saved resources.ServicePrincipalConfig
	require.NoError(t, json.Unmarshal(entry.State, &saved))
	require.Equal(t, remote.ApplicationId, saved.ApplicationId)

	root, err := yamlloader.LoadYAML("test", bytes.NewBufferString(`
resources:
  service_principals:
    sp1:
      display_name: sp
  apps:
    app1:
      name: app1
      config:
        env:
          - name: PRINCIPAL_ID
            value: ${resources.service_principals.sp1.application_id}
`))
	require.NoError(t, err)
	var cfg config.Root
	require.NoError(t, cfg.Mutate(func(dyn.Value) (dyn.Value, error) { return root, nil }))
	require.NoError(t, deployment.ResolveConfigAgainstState(&cfg, dyn.MustPathFromString("resources.apps.app1")))
	require.Equal(t, remote.ApplicationId, cfg.Resources.Apps["app1"].Config.Env[0].Value)
}
