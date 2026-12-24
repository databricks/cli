// Package crashedcreate registers invariant.CrashedCreate.
package crashedcreate

import "github.com/databricks/cli/acceptance/bundle/invariant"

func init() {
	invariant.Register("crashed_create", invariant.CrashedCreate)
}
