// Package crashedunbind registers invariant.CrashedUnbind.
package crashedunbind

import "github.com/databricks/cli/acceptance/bundle/invariant"

func init() {
	invariant.Register("crashed_unbind", invariant.CrashedUnbind)
}
