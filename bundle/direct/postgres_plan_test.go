package direct

import (
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"testing"

	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/libs/structs/structdiff"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/postgres"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func postgresPlanState(t *testing.T, adapter *dresources.Adapter, raw string) any {
	t.Helper()
	state := reflect.New(adapter.StateType().Elem()).Interface()
	require.NoError(t, json.Unmarshal([]byte(raw), state))
	return state
}

func postgresPlanChanges(t *testing.T, adapter *dresources.Adapter, old, desired, remote any) deployplan.Changes {
	t.Helper()
	localDiff, err := structdiff.GetStructDiff(old, desired, adapter.KeyedSlices())
	require.NoError(t, err)
	remoteDiff, err := structdiff.GetStructDiff(remote, desired, adapter.KeyedSlices())
	require.NoError(t, err)
	changes, err := prepareChanges(t.Context(), adapter, localDiff, remoteDiff, old, remote)
	require.NoError(t, err)
	data, err := json.Marshal(remote)
	require.NoError(t, err)
	remoteState := reflect.New(adapter.RemoteType().Elem()).Interface()
	require.NoError(t, json.Unmarshal(data, remoteState))
	require.NoError(t, addPerFieldActions(t.Context(), adapter, nil, changes, desired, remoteState, nil))
	return changes
}

func TestPostgresConfiguredFalseRepair(t *testing.T) {
	tests := []struct {
		resource string
		field    string
		config   string
	}{
		{
			resource: "postgres_projects",
			field:    "enable_pg_native_login",
			config:   `{"enable_pg_native_login":false}`,
		},
		{
			resource: "postgres_branches",
			field:    "is_protected",
			config:   `{"is_protected":false}`,
		},
		{
			resource: "postgres_endpoints",
			field:    "disabled",
			config:   `{"disabled":false}`,
		},
		{
			resource: "postgres_roles",
			field:    "attributes.createdb",
			config:   `{"attributes":{"createdb":false}}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.resource, func(t *testing.T) {
			adapter, err := dresources.NewAdapter(dresources.SupportedResources[tt.resource], tt.resource, nil)
			require.NoError(t, err)
			desired := postgresPlanState(t, adapter, tt.config)
			// Keep the attributes parent present to exercise a false leaf rather than a whole block.
			remote := postgresPlanState(t, adapter, `{"attributes":{}}`)
			changes := postgresPlanChanges(t, adapter, desired, desired, remote)
			require.Contains(t, changes, tt.field)
			assert.Equal(t, deployplan.Update, changes[tt.field].Action)
			assert.Equal(t, false, changes[tt.field].New)
			assert.Nil(t, changes[tt.field].Remote)

			// Bind/import can save the explicit config before it has ever been sent.
			unowned := postgresPlanState(t, adapter, `{}`)
			changes = postgresPlanChanges(t, adapter, unowned, desired, remote)
			assert.Equal(t, deployplan.Update, changes[tt.field].Action)

			changes = postgresPlanChanges(t, adapter, desired, desired, desired)
			assert.Equal(t, deployplan.Skip, getMaxAction(changes))
		})
	}
}

func TestPostgresFalseOwnershipControls(t *testing.T) {
	adapter, err := dresources.NewAdapter(dresources.SupportedResources["postgres_endpoints"], "postgres_endpoints", nil)
	require.NoError(t, err)
	absent := postgresPlanState(t, adapter, `{}`)
	owned := postgresPlanState(t, adapter, `{"disabled":false}`)
	assert.Equal(t, deployplan.Skip, getMaxAction(postgresPlanChanges(t, adapter, absent, absent, owned)))
	assert.Equal(t, deployplan.Update, postgresPlanChanges(t, adapter, owned, absent, owned)["disabled"].Action)
}

func TestPostgresRepairPreservesIgnoredZeros(t *testing.T) {
	tests := []struct {
		resource string
		config   string
	}{
		{
			resource: "postgres_endpoints",
			config:   `{"replace_existing":false}`,
		},
		{
			resource: "postgres_branches",
			config:   `{"purge_on_delete":false}`,
		},
		{
			resource: "external_locations",
			config:   `{"skip_validation":false}`,
		},
		{
			resource: "clusters",
			config:   `{"gcp_attributes":{"use_preemptible_executors":false,"local_ssd_count":0}}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.resource, func(t *testing.T) {
			adapter, err := dresources.NewAdapter(dresources.SupportedResources[tt.resource], tt.resource, nil)
			require.NoError(t, err)
			desired := postgresPlanState(t, adapter, tt.config)
			remote := postgresPlanState(t, adapter, `{"gcp_attributes":{}}`)
			assert.Equal(t, deployplan.Skip, getMaxAction(postgresPlanChanges(t, adapter, desired, desired, remote)))
		})
	}
}

func TestPostgresNestedRepair(t *testing.T) {
	tests := []struct {
		name     string
		resource string
		old      string
		desired  string
		updates  []string
	}{
		{
			name:     "map change retains minimum CU without reacquiring omitted siblings",
			resource: "postgres_projects",
			old:      `{"default_endpoint_settings":{"autoscaling_limit_min_cu":1,"autoscaling_limit_max_cu":4,"pg_settings":{"a":"old","b":"remove"},"suspend_timeout_duration":"600s"}}`,
			desired:  `{"default_endpoint_settings":{"autoscaling_limit_min_cu":1,"pg_settings":{"a":"new"}}}`,
			updates:  []string{"default_endpoint_settings.autoscaling_limit_min_cu", "default_endpoint_settings.pg_settings", "default_endpoint_settings.pg_settings['a']"},
		},
		{
			name:     "suspension change retains CU and map",
			resource: "postgres_projects",
			old:      `{"default_endpoint_settings":{"autoscaling_limit_min_cu":1,"autoscaling_limit_max_cu":4,"pg_settings":{"a":"same"},"suspend_timeout_duration":"600s"}}`,
			desired:  `{"default_endpoint_settings":{"autoscaling_limit_min_cu":1,"autoscaling_limit_max_cu":4,"pg_settings":{"a":"same"},"no_suspension":true}}`,
			updates:  []string{"default_endpoint_settings.autoscaling_limit_max_cu", "default_endpoint_settings.autoscaling_limit_min_cu", "default_endpoint_settings.no_suspension", "default_endpoint_settings.pg_settings"},
		},
		{
			name:     "CU change retains opaque suspension duration",
			resource: "postgres_projects",
			old:      `{"default_endpoint_settings":{"autoscaling_limit_min_cu":1,"autoscaling_limit_max_cu":4,"suspend_timeout_duration":"600s"}}`,
			desired:  `{"default_endpoint_settings":{"autoscaling_limit_min_cu":1,"autoscaling_limit_max_cu":8,"suspend_timeout_duration":"600s"}}`,
			updates:  []string{"default_endpoint_settings.autoscaling_limit_max_cu", "default_endpoint_settings.autoscaling_limit_min_cu", "default_endpoint_settings.suspend_timeout_duration"},
		},
		{
			name:     "endpoint group retains enabled readable secondaries",
			resource: "postgres_endpoints",
			old:      `{"group":{"min":1,"max":1,"enable_readable_secondaries":true}}`,
			desired:  `{"group":{"min":2,"max":2,"enable_readable_secondaries":true}}`,
			updates:  []string{"group.enable_readable_secondaries", "group.max", "group.min"},
		},
		{
			name:     "endpoint group retains explicitly disabled readable secondaries",
			resource: "postgres_endpoints",
			old:      `{"group":{"min":1,"max":1,"enable_readable_secondaries":false}}`,
			desired:  `{"group":{"min":2,"max":2,"enable_readable_secondaries":false}}`,
			updates:  []string{"group.enable_readable_secondaries", "group.max", "group.min"},
		},
		{
			name:     "endpoint group leaves omitted readable secondaries unowned",
			resource: "postgres_endpoints",
			old:      `{"group":{"min":1,"max":1}}`,
			desired:  `{"group":{"min":2,"max":2}}`,
			updates:  []string{"group.max", "group.min"},
		},
		{
			name:     "changed role attribute retains false siblings",
			resource: "postgres_roles",
			old:      `{"attributes":{"createdb":false,"createrole":false,"bypassrls":false}}`,
			desired:  `{"attributes":{"createdb":true,"createrole":false,"bypassrls":false}}`,
			updates:  []string{"attributes.bypassrls", "attributes.createdb", "attributes.createrole"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			adapter, err := dresources.NewAdapter(dresources.SupportedResources[tt.resource], tt.resource, nil)
			require.NoError(t, err)
			changes := postgresPlanChanges(t, adapter, postgresPlanState(t, adapter, tt.old), postgresPlanState(t, adapter, tt.desired), postgresPlanState(t, adapter, `{}`))
			var updates []string
			for path, change := range changes {
				// An already-applied remote value can require only a state update.
				if change.Action == deployplan.Update && change.Reason != deployplan.ReasonRemoteAlreadySet {
					updates = append(updates, path)
				}
			}
			slices.Sort(updates)
			assert.Equal(t, tt.updates, updates)
		})
	}
}

func TestPostgresRepairRequestConverges(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	client, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "testtoken"})
	require.NoError(t, err)
	adapter, err := dresources.NewAdapter(dresources.SupportedResources["postgres_projects"], "postgres_projects", client)
	require.NoError(t, err)
	old := postgresPlanState(t, adapter, `{"project_id":"repair","enable_pg_native_login":false,"default_endpoint_settings":{"autoscaling_limit_min_cu":1,"autoscaling_limit_max_cu":4,"suspend_timeout_duration":"600s","pg_settings":{"statement_timeout":"60000","log_min_duration_statement":"500"}}}`)
	id, _, err := adapter.DoCreate(t.Context(), old)
	require.NoError(t, err)
	before, err := client.Postgres.GetProject(t.Context(), postgres.GetProjectRequest{Name: id})
	require.NoError(t, err)

	requests := make(chan testserver.Request, 1)
	loseSpec := true
	server.RequestCallback = func(req *testserver.Request) {
		if req.Method == http.MethodGet && req.URL.Path == "/api/2.0/postgres/"+id && loseSpec {
			defer req.Workspace.LockUnlock()()
			project := req.Workspace.PostgresProjects[id]
			project.Spec = nil
			req.Workspace.PostgresProjects[id] = project
			loseSpec = false
		}
		if req.Method == http.MethodPatch {
			requests <- *req
		}
	}
	remote, err := adapter.DoRead(t.Context(), id)
	require.NoError(t, err)
	comparable, err := adapter.RemapState(remote)
	require.NoError(t, err)
	desired := postgresPlanState(t, adapter, `{"project_id":"repair","enable_pg_native_login":false,"default_endpoint_settings":{"autoscaling_limit_min_cu":1,"autoscaling_limit_max_cu":8,"suspend_timeout_duration":"600s","pg_settings":{"statement_timeout":"120000"}}}`)
	changes := postgresPlanChanges(t, adapter, old, desired, comparable)
	_, err = adapter.DoUpdate(t.Context(), id, desired, &deployplan.PlanEntry{Changes: changes})
	require.NoError(t, err)
	require.Len(t, requests, 1)
	req := <-requests
	assert.Equal(t, "spec.default_endpoint_settings.autoscaling_limit_max_cu,spec.default_endpoint_settings.autoscaling_limit_min_cu,spec.default_endpoint_settings.pg_settings,spec.default_endpoint_settings.suspension,spec.enable_pg_native_login", req.URL.Query().Get("update_mask"))
	assert.JSONEq(t, `{"spec":{"enable_pg_native_login":false,"default_endpoint_settings":{"autoscaling_limit_min_cu":1,"autoscaling_limit_max_cu":8,"suspend_timeout_duration":"600s","pg_settings":{"statement_timeout":"120000"}}}}`, string(req.Body))
	after, err := client.Postgres.GetProject(t.Context(), postgres.GetProjectRequest{Name: id})
	require.NoError(t, err)
	assert.Equal(t, before.Uid, after.Uid)
	assert.False(t, after.Status.EnablePgNativeLogin)
	assert.InDelta(t, 1.0, after.Status.DefaultEndpointSettings.AutoscalingLimitMinCu, 0)
	assert.InDelta(t, 8.0, after.Status.DefaultEndpointSettings.AutoscalingLimitMaxCu, 0)
	stored, err := json.Marshal(after.Spec)
	require.NoError(t, err)
	assert.JSONEq(t, `{"enable_pg_native_login":false,"default_endpoint_settings":{"autoscaling_limit_min_cu":1,"autoscaling_limit_max_cu":8,"suspend_timeout_duration":"600s","pg_settings":{"statement_timeout":"120000"}}}`, string(stored))
	remote, err = adapter.DoRead(t.Context(), id)
	require.NoError(t, err)
	comparable, err = adapter.RemapState(remote)
	require.NoError(t, err)
	assert.Equal(t, deployplan.Skip, getMaxAction(postgresPlanChanges(t, adapter, desired, desired, comparable)))
}

func TestPostgresRoleRepairRequest(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	client, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "testtoken"})
	require.NoError(t, err)
	adapter, err := dresources.NewAdapter(dresources.SupportedResources["postgres_roles"], "postgres_roles", client)
	require.NoError(t, err)
	const id = "projects/p/branches/b/roles/r"
	requests := make(chan testserver.Request, 1)
	seed := true
	server.RequestCallback = func(req *testserver.Request) {
		if seed {
			defer req.Workspace.LockUnlock()()
			req.Workspace.PostgresProjects["projects/p"] = postgres.Project{Name: "projects/p", ProjectId: "p"}
			req.Workspace.PostgresBranches["projects/p/branches/b"] = postgres.Branch{Name: "projects/p/branches/b", BranchId: "b", Parent: "projects/p"}
			req.Workspace.PostgresRoles[id] = postgres.Role{Name: id, RoleId: "r", Parent: "projects/p/branches/b", Status: &postgres.RoleRoleStatus{Attributes: &postgres.RoleAttributes{}}}
			seed = false
		}
		if req.Method == http.MethodPatch {
			requests <- *req
		}
	}
	old := postgresPlanState(t, adapter, `{"role_id":"r","parent":"projects/p/branches/b","attributes":{"createdb":false,"createrole":false,"bypassrls":false}}`)
	desired := postgresPlanState(t, adapter, `{"role_id":"r","parent":"projects/p/branches/b","attributes":{"createdb":true,"createrole":false,"bypassrls":false}}`)
	remote, err := adapter.DoRead(t.Context(), id)
	require.NoError(t, err)
	comparable, err := adapter.RemapState(remote)
	require.NoError(t, err)
	changes := postgresPlanChanges(t, adapter, old, desired, comparable)
	_, err = adapter.DoUpdate(t.Context(), id, desired, &deployplan.PlanEntry{Changes: changes})
	require.NoError(t, err)
	require.Len(t, requests, 1)
	req := <-requests
	assert.Equal(t, "spec.attributes.bypassrls,spec.attributes.createdb,spec.attributes.createrole", req.URL.Query().Get("update_mask"))
	assert.JSONEq(t, `{"spec":{"attributes":{"createdb":true,"createrole":false,"bypassrls":false}}}`, string(req.Body))
	after, err := client.Postgres.GetRole(t.Context(), postgres.GetRoleRequest{Name: id})
	require.NoError(t, err)
	assert.Equal(t, id, after.Name)
	stored, err := json.Marshal(after.Spec)
	require.NoError(t, err)
	assert.JSONEq(t, `{"attributes":{"createdb":true,"createrole":false,"bypassrls":false}}`, string(stored))
	remote, err = adapter.DoRead(t.Context(), id)
	require.NoError(t, err)
	comparable, err = adapter.RemapState(remote)
	require.NoError(t, err)
	assert.Equal(t, deployplan.Skip, getMaxAction(postgresPlanChanges(t, adapter, desired, desired, comparable)))
}

func TestPostgresEndpointGroupRepairRequest(t *testing.T) {
	tests := []struct {
		name    string
		old     string
		desired string
		mask    string
	}{
		{
			name:    "true",
			old:     `{"group":{"min":1,"max":1,"enable_readable_secondaries":true}}`,
			desired: `{"group":{"min":2,"max":2,"enable_readable_secondaries":true}}`,
			mask:    "spec.group.enable_readable_secondaries,spec.group.max,spec.group.min",
		},
		{
			name:    "false",
			old:     `{"group":{"min":1,"max":1,"enable_readable_secondaries":false}}`,
			desired: `{"group":{"min":2,"max":2,"enable_readable_secondaries":false}}`,
			mask:    "spec.group.enable_readable_secondaries,spec.group.max,spec.group.min",
		},
		{
			name:    "omitted",
			old:     `{"group":{"min":1,"max":1}}`,
			desired: `{"group":{"min":2,"max":2}}`,
			mask:    "spec.group.max,spec.group.min",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := testserver.New(t)
			testserver.AddDefaultHandlers(server)
			client, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "testtoken"})
			require.NoError(t, err)
			adapter, err := dresources.NewAdapter(dresources.SupportedResources["postgres_endpoints"], "postgres_endpoints", client)
			require.NoError(t, err)
			const id = "projects/p/branches/b/endpoints/e"
			requests := make(chan testserver.Request, 1)
			seed := true
			server.RequestCallback = func(req *testserver.Request) {
				if seed {
					defer req.Workspace.LockUnlock()()
					req.Workspace.PostgresProjects["projects/p"] = postgres.Project{Name: "projects/p", ProjectId: "p"}
					req.Workspace.PostgresBranches["projects/p/branches/b"] = postgres.Branch{Name: "projects/p/branches/b", BranchId: "b", Parent: "projects/p"}
					req.Workspace.PostgresEndpoints[id] = postgres.Endpoint{Name: id, Status: &postgres.EndpointStatus{}}
					seed = false
				}
				if req.Method == http.MethodPatch {
					requests <- *req
				}
			}
			old := postgresPlanState(t, adapter, tt.old)
			desired := postgresPlanState(t, adapter, tt.desired)
			remote, err := adapter.DoRead(t.Context(), id)
			require.NoError(t, err)
			comparable, err := adapter.RemapState(remote)
			require.NoError(t, err)
			changes := postgresPlanChanges(t, adapter, old, desired, comparable)
			_, err = adapter.DoUpdate(t.Context(), id, desired, &deployplan.PlanEntry{Changes: changes})
			require.NoError(t, err)
			require.Len(t, requests, 1)
			req := <-requests
			assert.Equal(t, tt.mask, req.URL.Query().Get("update_mask"))
			remote, err = adapter.DoRead(t.Context(), id)
			require.NoError(t, err)
			comparable, err = adapter.RemapState(remote)
			require.NoError(t, err)
			assert.Equal(t, deployplan.Skip, getMaxAction(postgresPlanChanges(t, adapter, desired, desired, comparable)))
		})
	}
}
