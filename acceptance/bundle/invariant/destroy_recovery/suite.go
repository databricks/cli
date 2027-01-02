// Package destroyrecovery registers invariant.DestroyRecovery.
package destroyrecovery

import "github.com/databricks/cli/acceptance/bundle/invariant"

func init() {
	invariant.Register("destroy_recovery", func(v invariant.Variant) { invariant.RunRecovery(v, invariant.DestroyRecovery) })
}
