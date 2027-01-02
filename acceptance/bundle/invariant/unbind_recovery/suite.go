// Package unbindrecovery registers invariant.UnbindRecovery.
package unbindrecovery

import "github.com/databricks/cli/acceptance/bundle/invariant"

func init() {
	invariant.Register("unbind_recovery", func(v invariant.Variant) { invariant.RunRecovery(v, invariant.UnbindRecovery) })
}
