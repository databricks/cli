// Package migraterecovery registers invariant.MigrateRecovery.
package migraterecovery

import "github.com/databricks/cli/acceptance/bundle/invariant"

func init() {
	invariant.Register("migrate_recovery", func(v invariant.Variant) { invariant.RunRecovery(v, invariant.MigrateRecovery) })
}
