package recap2026

import (
	"context"
	"time"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/shellquote"
)

// The `air run` recap hint shows from recapHintFirstDay through
// recapHintLastDay inclusive, in the user's local time zone, and then expires
// on its own. Dates are ISO 8601 so they compare correctly as strings.
const (
	recapHintFirstDay = "2026-12-01"
	recapHintLastDay  = "2027-01-31"
)

func recapHint(profile string) string {
	command := recap2026Command
	if profile != "" {
		command += " -p " + shellquote.BashArg(profile)
	}
	return "Thank you for building AI with Databricks! See your 2026 recap: `" + command + "`"
}

func recapHintActive(now time.Time) bool {
	day := now.Format(time.DateOnly)
	return day >= recapHintFirstDay && day <= recapHintLastDay
}

// PrintHint prints the hint to stderr while the window is open, so it
// never mixes into stdout that a script may be parsing. Callers invoke it only
// for text output; JSON output never carries it.
func PrintHint(ctx context.Context, now time.Time, profile string) {
	if !recapHintActive(now) {
		return
	}
	cmdio.LogString(ctx, "\n"+recapHint(profile))
}
