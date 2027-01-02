// Package concurrentfaults registers invariant.ConcurrentFaults.
package concurrentfaults

import "github.com/databricks/cli/acceptance/bundle/invariant"

func init() {
	invariant.Register("concurrent_faults", invariant.ConcurrentFaults)
}
