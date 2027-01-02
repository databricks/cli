// Package crashedbind registers invariant.CrashedBind.
package crashedbind

import "github.com/databricks/cli/acceptance/bundle/invariant"

func init() {
	invariant.Register("crashed_bind", invariant.CrashedBind)
}
