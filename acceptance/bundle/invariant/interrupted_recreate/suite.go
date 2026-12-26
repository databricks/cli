// Package interruptedrecreate checks that a deploy interrupted by a lasting backend error at any
// request of a node's recreate is finished by the next deploy (see invariant.InterruptedRecreate).
package interruptedrecreate

import "github.com/databricks/cli/acceptance/bundle/invariant"

func init() {
	invariant.Register("interrupted_recreate", invariant.InterruptedRecreate)
}
