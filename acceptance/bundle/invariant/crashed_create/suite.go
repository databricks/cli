// Package crashedcreate checks that a deploy whose CLI process dies between any two of its events
// is finished by the next deploy (see invariant.CrashedCreate).
package crashedcreate

import "github.com/databricks/cli/acceptance/bundle/invariant"

func init() {
	invariant.Register("crashed_create", invariant.CrashedCreate)
}
