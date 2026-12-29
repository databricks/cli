// Package interruptedupdate checks that a deploy interrupted by a lasting backend error at any
// request of a node's update is finished by the next deploy (see invariant.InterruptedUpdate).
package interruptedupdate

import "github.com/databricks/cli/acceptance/bundle/invariant"

func init() {
	invariant.Register("interrupted_update", invariant.InterruptedUpdate)
}
