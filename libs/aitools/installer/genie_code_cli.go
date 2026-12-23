package installer

import (
	"context"
	"os"
	"path/filepath"

	"github.com/databricks/cli/libs/env"
	"golang.org/x/mod/semver"
)

// Genie Code CLI (github.com/databricks/genie-code-cli) ships the Databricks
// skills itself instead of installing the databricks plugin, so it is not in
// agents.Registry. It stages each skills release in its own directory,
// $GENIE_HOME/databricks-skills/<version>/ (GENIE_HOME defaults to ~/.genie),
// downloads newer releases at runtime, and loads the newest staged one.
//
// The tool name is genie-code-cli rather than genie: Genie and Genie Code (the
// in-workspace assistant, upstream/genie-code) are separate products, and only
// Genie Code CLI stages skills here.
const (
	genieCodeCLIToolName        = "genie-code-cli"
	genieCodeCLIHomeEnv         = "GENIE_HOME"
	genieCodeCLIDefaultHomeDir  = ".genie"
	genieCodeCLISkillsDirectory = "databricks-skills"
)

// GenieCodeCLISkillsVersion returns the newest Databricks skills release staged by
// Genie Code CLI, e.g. "0.2.75", or "" when none is staged. Only exact X.Y.Z
// directory names count, as in Genie Code CLI's own selection; staging and leftover
// directories have other names.
//
// Genie Code CLI loads this release unless an admin turned off its update check, in
// which case it keeps loading the release it bundles. A newer release is only
// downloaded while that check is on, so the newest staged release is the one
// Genie Code CLI loads in practice.
func GenieCodeCLISkillsVersion(ctx context.Context) string {
	home := env.Get(ctx, genieCodeCLIHomeEnv)
	if home == "" {
		userHome, err := env.UserHomeDir(ctx)
		if err != nil {
			return ""
		}
		home = filepath.Join(userHome, genieCodeCLIDefaultHomeDir)
	}

	entries, err := os.ReadDir(filepath.Join(home, genieCodeCLISkillsDirectory))
	if err != nil {
		return ""
	}

	newest := ""
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		v := "v" + entry.Name()
		// Canonical drops build metadata and fills in missing parts, so the
		// equality check keeps exact X.Y.Z names only.
		if semver.Canonical(v) != v || semver.Prerelease(v) != "" {
			continue
		}
		if newest == "" || semver.Compare(v, newest) > 0 {
			newest = v
		}
	}
	if newest == "" {
		return ""
	}
	return newest[1:]
}
