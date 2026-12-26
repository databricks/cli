// Package rules computes and checks configuration values with rules: plain Go functions, each of
// which gives one field (or one derived value) from the values it reads, or checks one. The
// //spec: directives above a function say what it computes and where its arguments come from;
// bundle/internal/rulesgen reads them and generates rules_generated.go, which calls the rules in
// the order their inputs require, one function per file. README.md describes the directives.
package rules

import (
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
)

// placeAt gives the diagnostics of a check on path p the path and the locations they don't set:
// the path is p, the locations are those of the first path.
func placeAt(r *config.Root, p *structpath.PathNode, diags diag.Diagnostics) diag.Diagnostics {
	for i := range diags {
		if len(diags[i].Paths) == 0 {
			diags[i].Paths = []*structpath.PathNode{p}
		}
		if len(diags[i].Locations) == 0 {
			diags[i].Locations = r.GetLocationsOf(diags[i].Paths[0])
		}
	}
	return diags
}
