// Package crashedupdate registers invariant.CrashedUpdate.
package crashedupdate

import "github.com/databricks/cli/acceptance/bundle/invariant"

func init() {
	invariant.Register("crashed_update", invariant.CrashedUpdate)
}
