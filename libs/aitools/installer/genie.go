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
const (
	genieToolName        = "genie"
	genieHomeEnv         = "GENIE_HOME"
	genieDefaultHomeDir  = ".genie"
	genieSkillsDirectory = "databricks-skills"
)

// GenieSkillsVersion returns the newest Databricks skills release staged by
// Genie Code CLI, e.g. "0.2.75", or "" when none is staged. Only exact X.Y.Z
// directory names count, as in Genie's own selection; staging and leftover
// directories have other names.
//
// Genie loads this release unless an admin turned off its update check, in
// which case it keeps loading the release it bundles. A newer release is only
// downloaded while that check is on, so the newest staged release is the one
// Genie loads in practice.
func GenieSkillsVersion(ctx context.Context) string {
	home := env.Get(ctx, genieHomeEnv)
	if home == "" {
		userHome, err := env.UserHomeDir(ctx)
		if err != nil {
			return ""
		}
		home = filepath.Join(userHome, genieDefaultHomeDir)
	}

	entries, err := os.ReadDir(filepath.Join(home, genieSkillsDirectory))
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
