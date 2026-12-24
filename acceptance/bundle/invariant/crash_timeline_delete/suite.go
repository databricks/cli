// Package crashtimelinedelete checks that a deploy that deletes, whose CLI process dies between any two
// of its events, is finished by the next deploy (see invariant.CrashTimelineDelete).
package crashtimelinedelete

import "github.com/databricks/cli/acceptance/bundle/invariant"

func init() {
	invariant.Register("crash_timeline_delete", invariant.CrashTimelineDelete)
}
