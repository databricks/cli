// Package crasheddelete checks that a deploy that deletes, whose CLI process dies between any two
// of its events, is finished by the next deploy (see invariant.CrashedDelete).
package crasheddelete

import "github.com/databricks/cli/acceptance/bundle/invariant"

func init() {
	invariant.Register("crashed_delete", invariant.CrashedDelete)
}
