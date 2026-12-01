package acceptance_test

import (
	"regexp"

	"github.com/databricks/cli/libs/testdiff"
)

// dbrReplacements removes output that only exists on DBR: the SDK appends runtime/<version> to the
// user agent, and telemetry reports dbr_version, pretty or JSON-escaped in protoLogs. dbr_version is
// never the last field (execution_time_ms is never omitted), so it always has a trailing comma.
func dbrReplacements(version string) []testdiff.Replacement {
	return []testdiff.Replacement{
		{Old: regexp.MustCompile(" runtime/" + regexp.QuoteMeta(version)), New: ""},
		{Old: regexp.MustCompile(`(\n\s*)?\\?"dbr_version\\?": ?\\?"` + regexp.QuoteMeta(version) + `\\?",`), New: ""},
	}
}
