// Package bindrecovery registers invariant.BindRecovery.
package bindrecovery

import "github.com/databricks/cli/acceptance/bundle/invariant"

func init() {
	invariant.Register("bind_recovery", func(v invariant.Variant) { invariant.RunRecovery(v, invariant.BindRecovery) })
}
