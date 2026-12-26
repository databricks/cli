// Package crashedrecreate registers invariant.CrashedRecreate.
package crashedrecreate

import "github.com/databricks/cli/acceptance/bundle/invariant"

func init() {
	invariant.Register("crashed_recreate", invariant.CrashedRecreate)
}
