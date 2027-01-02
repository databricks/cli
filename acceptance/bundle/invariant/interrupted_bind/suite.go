// Package interruptedbind registers invariant.InterruptedBind.
package interruptedbind

import "github.com/databricks/cli/acceptance/bundle/invariant"

func init() {
	invariant.Register("interrupted_bind", invariant.InterruptedBind)
}
