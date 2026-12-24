// Package crashtimeline checks that a deploy whose CLI process dies between any two of its events
// is finished by the next deploy (see invariant.CrashTimeline).
package crashtimeline

import "github.com/databricks/cli/acceptance/bundle/invariant"

func init() {
	invariant.Register("crash_timeline", invariant.CrashTimeline)
}
