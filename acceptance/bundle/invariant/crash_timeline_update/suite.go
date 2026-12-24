// Package crashtimelineupdate checks that a deploy that updates, whose CLI process dies between any two
// of its events, is finished by the next deploy (see invariant.CrashTimelineUpdate).
package crashtimelineupdate

import "github.com/databricks/cli/acceptance/bundle/invariant"

func init() {
	invariant.Register("crash_timeline_update", invariant.CrashTimelineUpdate)
}
