// Package crasheddelete registers invariant.CrashedDelete.
package crasheddelete

import "github.com/databricks/cli/acceptance/bundle/invariant"

func init() {
	invariant.Register("crashed_delete", invariant.CrashedDelete)
}
