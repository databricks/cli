// Package interruptedcreate checks that a deploy interrupted by a lasting backend error at any
// request of a node's create is finished by the next deploy (see invariant.InterruptedCreate).
package interruptedcreate

import "github.com/databricks/cli/acceptance/bundle/invariant"

func init() {
	invariant.Register("interrupted_create", invariant.InterruptedCreate)
}
