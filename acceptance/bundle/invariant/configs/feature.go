package configs

import (
	"fmt"

	"github.com/databricks/cli/acceptance/bundle/invariant"
)

func init() {
	invariant.RegisterConfigHooks("feature.yml.tmpl", invariant.ConfigHooks{Init: featureInit, Cleanup: featureCleanup})
}

// The feature's delta_table_source must already exist, and the harness provisions no tables
// of its own.
func featureInit(v invariant.Variant) {
	schemaName := "feat_inv_" + v.UniqueName()
	v.MustCLI("schemas", "create", schemaName, "main", "-o", "json")
	v.RunSQLStatements([]string{
		fmt.Sprintf("CREATE TABLE main.%s.source_table (id INT, value STRING, timestamp TIMESTAMP) USING DELTA", schemaName),
	}, "45s")
}

func featureCleanup(v invariant.Variant) {
	schemaName := "feat_inv_" + v.UniqueName()
	_, _, _ = v.RunCLI("tables", "delete", fmt.Sprintf("main.%s.source_table", schemaName))
	_, _, _ = v.RunCLI("schemas", "delete", "main."+schemaName)
}
