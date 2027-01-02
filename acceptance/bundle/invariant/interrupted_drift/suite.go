// Package interrupteddrift checks that a deploy restoring a remote changed outside the bundle,
// interrupted by a lasting backend error at any request, is finished by the next deploy (see
// invariant.InterruptedDrift).
package interrupteddrift

import "github.com/databricks/cli/acceptance/bundle/invariant"

func init() {
	invariant.Register("interrupted_drift", invariant.InterruptedDrift)
}
