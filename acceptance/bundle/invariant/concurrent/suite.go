// Package concurrent registers invariant.Concurrent.
package concurrent

import "github.com/databricks/cli/acceptance/bundle/invariant"

func init() {
	invariant.Register("concurrent", invariant.Concurrent)
}
