// Package skills implements the `databricks skills` command group. The group
// is registered only when libs/skills.Enabled is true, and is hidden from help.
package skills

import (
	"context"
	"time"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/internal/build"
	"github.com/databricks/cli/libs/cmdio"
	libskills "github.com/databricks/cli/libs/skills"
	"github.com/spf13/cobra"
	"golang.org/x/mod/semver"
)

// Spec declares the skills command group.
var Spec = root.CommandSpec{
	Use:    "skills",
	Short:  "List, read and search Databricks skills",
	Hidden: true,
	Build:  buildCommand,
}

func buildCommand(_ context.Context, cmd *cobra.Command) {
	cmd.AddCommand(newListCmd())
	cmd.AddCommand(newReadCmd())
	cmd.AddCommand(newListFilesCmd())
	cmd.AddCommand(newReadFileCmd())
	cmd.AddCommand(newSearchCmd())
	recordRuns(cmd)
}

// needsNewerCLI reports whether the running CLI is older than the skill's
// min_cli_version. A development build compares below the release it builds
// toward, so it counts as older than a skill that needs that release.
func needsNewerCLI(s libskills.Skill) bool {
	return s.MinCLIVer != "" && semver.Compare("v"+build.GetInfo().Version, "v"+s.MinCLIVer) < 0
}

// printProvenance says on stderr where a catalog that is not live came from. A
// catalog from DATABRICKS_SKILLS_DIR is not stale and prints nothing.
func printProvenance(ctx context.Context, catalog *libskills.Catalog) {
	if catalog.Stale {
		cmdio.LogString(ctx, libskills.ProvenanceLine(catalog, time.Now()))
	}
}

// printReadProvenance does the same after a file read, when the bytes came from
// another copy than the catalog the command printed, as when the read fell back
// to the bundled copy.
func printReadProvenance(ctx context.Context, src libskills.Source, catalog *libskills.Catalog) {
	served := libskills.Served(src)
	if served != nil && served != catalog && (served.Label != catalog.Label || served.Version != catalog.Version) {
		printProvenance(ctx, served)
	}
}

// servedLabel names the copy the bytes of a read came from: the label of the
// catalog the command printed, unless the read fell back to another copy.
func servedLabel(src libskills.Source, catalog *libskills.Catalog) string {
	if served := libskills.Served(src); served != nil {
		return served.Label
	}
	return catalog.Label
}
