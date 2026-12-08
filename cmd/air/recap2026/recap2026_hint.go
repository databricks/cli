package recap2026

import (
	"context"
	"time"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/shellquote"
)

// The `air run` wrap-up hint shows from wrapUpHintFirstDay through
// wrapUpHintLastDay inclusive, in the user's local time zone, and then expires
// on its own. Dates are ISO 8601 so they compare correctly as strings.
const (
	wrapUpHintFirstDay = "2026-12-01"
	wrapUpHintLastDay  = "2027-01-31"
)

func wrapUpHint(profile string) string {
	command := recap2026Command
	if profile != "" {
		command += " -p " + shellquote.BashArg(profile)
	}
	return "Thank you for building AI with Databricks! See your 2026 wrapped: `" + command + "`"
}

func wrapUpHintActive(now time.Time) bool {
	day := now.Format(time.DateOnly)
	return day >= wrapUpHintFirstDay && day <= wrapUpHintLastDay
}

// PrintHint prints the hint to stderr while the window is open, so it
// never mixes into stdout that a script may be parsing. Callers invoke it only
// for text output; JSON output never carries it.
func PrintHint(ctx context.Context, now time.Time, profile string) {
	if !wrapUpHintActive(now) {
		return
	}
	cmdio.LogString(ctx, "\n"+wrapUpHint(profile))
}
