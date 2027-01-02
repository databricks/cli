// Package interruptedunbind registers invariant.InterruptedUnbind.
package interruptedunbind

import "github.com/databricks/cli/acceptance/bundle/invariant"

func init() {
	invariant.Register("interrupted_unbind", invariant.InterruptedUnbind)
}
