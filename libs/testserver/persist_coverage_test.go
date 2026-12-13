package testserver

import (
	"reflect"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
)

// worldInterfaceFields are the fields reachable from FakeWorkspace that hold an
// interface. The codec saves only the concrete types in interfaceTypes there, so each
// one is listed here after checking what it holds.
var worldInterfaceFields = map[string]bool{
	// Decoded request bodies: maps, lists, strings, numbers and booleans.
	"testserver.snapshotRecord.ACL":       true,
	"testserver.snapshotRecord.CanManage": true,
}

// worldSavedFields are the FakeWorkspace fields SaveWorld saves. With worldSkippedFields
// they name every field, so that a field added to FakeWorkspace fails
// TestWorldFieldCoverage until someone decides whether it is state to save or not.
var worldSavedFields = []string{
	"directories", "files", "repoIdByPath", "filesAPI", "filesWritten", "dbfs",
	"sandboxFiles", "deletedSandboxes", "snapshots",
	"Jobs", "JobRuns", "JobRunOutputs", "JobRunIdempotency",
	"Pipelines", "PipelineUpdates", "Monitors", "DataQualityMonitors", "Sandboxes", "Apps",
	"Schemas", "Grants", "Volumes", "Dashboards", "PublishedDashboards",
	"GenieSpaces", "GenieAgents", "GenieAgentIDsInTrash",
	"SqlWarehouses", "Alerts", "PurgedAlertIDs", "Experiments",
	"ModelRegistryModels", "ModelRegistryModelIDs",
	"Clusters", "ClusterLibraries", "InstancePools", "ClusterPolicies",
	"Catalogs", "ExternalLocations", "RegisteredModels", "ModelServices", "McpServices",
	"McpUserCredentials", "ModelProviderServices", "RegisteredModelVersions",
	"Features", "ServingEndpoints", "VectorSearchEndpoints", "VectorSearchIndexes",
	"VectorSearchIndexesPendingDeletion", "MaterializationSets", "Operations", "FeatureSpecs",
	"SecretScopes", "Secrets", "Acls", "UCSecrets", "WorkspaceSettings", "Permissions",
	"Groups", "Repos", "DatabaseInstances", "DatabaseCatalogs", "SyncedDatabaseTables",
	"PostgresProjects", "PostgresBranches", "PostgresCatalogs", "PostgresDatabases",
	"PostgresEndpoints", "PostgresRoles", "PostgresSyncedTables", "PostgresSnapshotSchedules",
	"PostgresDataApis", "PostgresOperations",
	"postgresImplicitBranches", "postgresImplicitEndpoints",
	"currentUser", "seeded",
	"DmsDeployments", "DmsDeploymentNodes", "GitWebhookTriggers",
	"sshTunnelHostKeyPEM", "sshTunnelHostPublicKey",
	"Assumed", "ServicePrincipals", "NotificationDestinations",
	"LegacyDashboards", "SqlAlerts", "SqlQueries", "Metastores", "UsagePolicies",
}

// unsavableFields walks the types reachable from FakeWorkspace and returns, as
// "Type.Field", every field the codec cannot save.
func unsavableFields() (unsavable, interfaces []string) {
	seen := map[reflect.Type]bool{}
	var walk func(t reflect.Type, at string)
	walk = func(t reflect.Type, at string) {
		if t == timeType() || jsonTypes()[t] || transientTypes()[t] {
			return
		}
		switch t.Kind() {
		case reflect.Func, reflect.Chan, reflect.UnsafePointer, reflect.Complex64, reflect.Complex128, reflect.Invalid:
			unsavable = append(unsavable, at)
		case reflect.Interface:
			interfaces = append(interfaces, at)
		case reflect.Pointer, reflect.Slice, reflect.Array:
			walk(t.Elem(), at)
		case reflect.Map:
			walk(t.Key(), at)
			walk(t.Elem(), at)
		case reflect.Struct:
			if seen[t] {
				return
			}
			seen[t] = true
			for field := range t.Fields() {
				if t == reflect.TypeFor[FakeWorkspace]() {
					if _, skipped := worldSkippedFields[field.Name]; skipped {
						continue
					}
				}
				walk(field.Type, t.String()+"."+field.Name)
			}
		default:
			// Booleans, numbers and strings are always savable.
		}
	}
	walk(reflect.TypeFor[FakeWorkspace](), "FakeWorkspace")
	slices.Sort(unsavable)
	interfaces = slices.Compact(slices.Sorted(slices.Values(interfaces)))
	return unsavable, interfaces
}

// TestWorldFieldCoverage fails when a field is added to the workspace's state that the
// codec cannot save. Add it to worldSkippedFields with a reason if it should not be
// saved, or make it savable.
func TestWorldFieldCoverage(t *testing.T) {
	unsavable, interfaces := unsavableFields()
	assert.Empty(t, unsavable, "fields the world cannot be saved with")

	var unlisted []string
	for _, field := range interfaces {
		if !worldInterfaceFields[field] {
			unlisted = append(unlisted, field)
		}
	}
	assert.Empty(t, unlisted, "interface fields not in worldInterfaceFields")
	for field := range worldInterfaceFields {
		assert.Contains(t, interfaces, field, "worldInterfaceFields names a field that no longer exists")
	}

	workspaceType := reflect.TypeFor[FakeWorkspace]()
	var fields []string
	for field := range workspaceType.Fields() {
		name := field.Name
		fields = append(fields, name)
		_, skipped := worldSkippedFields[name]
		saved := slices.Contains(worldSavedFields, name)
		assert.True(t, skipped || saved, "FakeWorkspace.%s is neither in worldSavedFields nor in worldSkippedFields", name)
		assert.False(t, skipped && saved, "FakeWorkspace.%s is both saved and skipped", name)
	}
	for name := range worldSkippedFields {
		assert.Contains(t, fields, name, "worldSkippedFields names a field FakeWorkspace no longer has")
	}
	for _, name := range worldSavedFields {
		assert.Contains(t, fields, name, "worldSavedFields names a field FakeWorkspace no longer has")
	}
}
