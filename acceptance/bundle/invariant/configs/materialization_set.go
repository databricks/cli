package configs

import (
	"fmt"

	"github.com/databricks/cli/acceptance/bundle/invariant"
)

func init() {
	invariant.RegisterConfigHooks("materialization_set.yml.tmpl", invariant.ConfigHooks{Init: materializationSetInit, Cleanup: materializationSetCleanup})
}

// Its feature's delta_table_source must already exist, as for feature.yml.tmpl.
func materializationSetInit(v invariant.Variant) {
	schemaName := "matset_inv_" + v.UniqueName()
	v.MustCLI("schemas", "create", schemaName, "main", "-o", "json")
	v.RunSQLStatements([]string{
		fmt.Sprintf("CREATE TABLE main.%s.source_table (id INT, value STRING, timestamp TIMESTAMP) USING DELTA", schemaName),
	}, "45s")
}

// The offline materialization leaves tables of its own behind, so the schema is dropped
// with --force (CASCADE).
func materializationSetCleanup(v invariant.Variant) {
	schemaName := "matset_inv_" + v.UniqueName()
	_, _, _ = v.RunCLI("tables", "delete", fmt.Sprintf("main.%s.source_table", schemaName))
	_, _, _ = v.RunCLI("schemas", "delete", "main."+schemaName, "--force")
}
