// Package interrupteddelete checks that a deploy interrupted by a lasting backend error at any
// request of a node's delete is finished by the next deploy (see invariant.InterruptedDelete).
package interrupteddelete

import "github.com/databricks/cli/acceptance/bundle/invariant"

func init() {
	invariant.Register("interrupted_delete", invariant.InterruptedDelete)
}
