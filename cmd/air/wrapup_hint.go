package aircmd

import (
	"context"
	"time"

	"github.com/databricks/cli/libs/cmdio"
)

// The `air run` wrap-up hint shows from wrapUpHintFirstDay through
// wrapUpHintLastDay inclusive, in the user's local time zone, and then expires
// on its own. Dates are ISO 8601 so they compare correctly as strings.
const (
	wrapUpHintFirstDay = "2026-12-01"
	wrapUpHintLastDay  = "2027-01-31"
)

const wrapUpHint = "Run `databricks air run --" + wrapUpFlag + "` to see your 2026 in a wrap"

// wrapUpHintClock is the clock the hint window is checked against; tests
// override it to pin the date.
var wrapUpHintClock = time.Now

func wrapUpHintActive(now time.Time) bool {
	day := now.Format(time.DateOnly)
	return day >= wrapUpHintFirstDay && day <= wrapUpHintLastDay
}

// printWrapUpHint prints the hint to stderr while the window is open, so it
// never mixes into stdout that a script may be parsing. Callers invoke it only
// for text output; JSON output never carries it.
func printWrapUpHint(ctx context.Context) {
	if !wrapUpHintActive(wrapUpHintClock()) {
		return
	}
	cmdio.LogString(ctx, "\n"+wrapUpHint)
}
