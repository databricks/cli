package rules

// selectUsed records in telemetry that --select was used. It runs during initialize so that the
// metric is set even for a deploy that loads a prebuilt plan and so skips the plan run.
//
//spec:output Telemetry.SelectUsed
//spec:arg selectors b.Select
func selectUsed(selectors []string) (bool, bool) {
	return true, len(selectors) > 0
}
