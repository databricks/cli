// Package crasheddrift registers invariant.CrashedDrift.
package crasheddrift

import "github.com/databricks/cli/acceptance/bundle/invariant"

func init() {
	invariant.Register("crashed_drift", invariant.CrashedDrift)
}
