package configs

import (
	"fmt"

	"github.com/databricks/cli/acceptance/bundle/invariant"
)

func init() {
	invariant.RegisterConfigHooks("feature_spec.yml.tmpl", invariant.ConfigHooks{Init: featureSpecInit, Cleanup: featureSpecCleanup})
}

// Creating a feature spec resolves its lookup table in Unity Catalog. This does what
// feature_spec_fixtures in acceptance/bundle/script.prepare does for other tests: creates the
// schema and runs bin/create_feature_spec_fixtures.py's statements.
func featureSpecInit(v invariant.Variant) {
	schemaName := "fspec_inv_" + v.UniqueName()
	v.MustCLI("schemas", "create", schemaName, "main", "-o", "json")
	full := "main." + schemaName
	v.RunSQLStatements([]string{
		fmt.Sprintf("CREATE TABLE %s.user_features (user_id INT NOT NULL, age INT, country STRING, CONSTRAINT user_features_pk PRIMARY KEY (user_id))", full),
		fmt.Sprintf("CREATE TABLE %s.tenant_user_features (tenant_id INT NOT NULL, user_id INT NOT NULL, age INT, country STRING, CONSTRAINT tenant_user_features_pk PRIMARY KEY (tenant_id, user_id))", full),
		fmt.Sprintf("CREATE FUNCTION %s.score(x INT) RETURNS DOUBLE LANGUAGE PYTHON AS $$ return float(x) $$", full),
		fmt.Sprintf("CREATE FUNCTION %s.country_score(x INT, y STRING) RETURNS DOUBLE LANGUAGE PYTHON AS $$ return float(x) + len(y) $$", full),
	}, "50s")
}

func featureSpecCleanup(v invariant.Variant) {
	_, _, _ = v.RunCLI("schemas", "delete", "main.fspec_inv_"+v.UniqueName(), "--force")
}
