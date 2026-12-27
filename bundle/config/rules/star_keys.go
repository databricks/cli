package rules

import (
	"strings"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/diag"
)

// The telemetry is recorded before the check below reports, as an error of the check ends the run.
//
//spec:output Telemetry.ResourceKeyHasStar
func resourceKeyHasStar(resources config.Resources) (bool, bool) {
	for _, group := range resources.AllResources() {
		for key := range group.Resources {
			if strings.Contains(key, "*") {
				return true, true
			}
		}
	}
	return false, false
}

// A resource key with "*" is unusable already: a reference to it (${resources.jobs.foo*bar.id})
// does not parse, so nothing can point at it, and it cannot have permissions or grants. "*" is
// also how --select spells a pattern. The commands that only read a deployment warn instead.
//
//spec:check resources
//spec:locations exact
//spec:arg allowStar b.AllowStarInResourceKey
func noStarInResourceKey(value config.Resources, allowStar bool) diag.Diagnostics {
	return resourceKeyDiagnostics(value, allowStar, "*", `resource key %q contains "*", which is not allowed`)
}
