package configs

import (
	"fmt"

	"github.com/databricks/cli/acceptance/bundle/invariant"
)

func init() {
	invariant.RegisterConfigHooks("synced_database_table.yml.tmpl", invariant.ConfigHooks{Init: syncedDatabaseTableInit, Cleanup: syncedDatabaseTableCleanup})
}

// A source table of its own per run, to stay under the limit of 20 synced tables per source.
func syncedDatabaseTableInit(v invariant.Variant) {
	schemaName := "test_synced_" + v.UniqueName()
	v.MustCLI("schemas", "create", schemaName, "main", "-o", "json")
	v.RunSQLStatements([]string{
		fmt.Sprintf("CREATE TABLE main.%s.trips_source AS SELECT * FROM samples.nyctaxi.trips LIMIT 10", schemaName),
	}, "45s")
}

func syncedDatabaseTableCleanup(v invariant.Variant) {
	schemaName := "test_synced_" + v.UniqueName()
	_, _, _ = v.RunCLI("tables", "delete", fmt.Sprintf("main.%s.trips_source", schemaName))
	_, _, _ = v.RunCLI("schemas", "delete", "main."+schemaName)
}
