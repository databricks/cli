// Package crashedupdate checks that a deploy that updates, whose CLI process dies between any two
// of its events, is finished by the next deploy (see invariant.CrashedUpdate).
package crashedupdate

import "github.com/databricks/cli/acceptance/bundle/invariant"

func init() {
	invariant.Register("crashed_update", invariant.CrashedUpdate)
}
