// Package cards defines the desktop-only tip cards shown on the browser
// landing page after `databricks auth login` succeeds. Each card lives in its
// own file with an eligibility predicate and a builder so copy, links, and
// targeting rules can be reviewed independently. Card icons are embedded from
// icons/.
package cards

import (
	"context"
	"embed"
	"math/rand/v2"
	"os"
	"os/exec"
	"runtime"
	"strings"

	"github.com/databricks/cli/bundle/config"
	bundleenv "github.com/databricks/cli/bundle/env"
	"github.com/databricks/cli/libs/auth/landing"
	"github.com/databricks/cli/libs/folders"
	"github.com/databricks/cli/libs/shellquote"
	"github.com/databricks/cli/libs/skills"
)

//go:embed icons/*.svg
var iconFS embed.FS

const defaultProfileName = "DEFAULT"

// Options describes the login target used to filter eligible tip cards and
// format their commands.
type Options struct {
	// Profile is the saved CLI profile name (if any). Empty or "DEFAULT" omits
	// the `-p` flag from suggested commands.
	Profile string
	// Workspace reports whether the login produces a workspace-capable profile.
	// Account-only and resource-scoped logins set this to false so workspace
	// commands are not suggested.
	Workspace bool
}

type cardContext struct {
	goos          string
	profile       string
	workspace     bool
	agentDisabled bool
	hasGenie      bool
	inBundle      bool
}

type entry struct {
	eligible func(cardContext) bool
	build    func(cardContext) *landing.Card
}

var catalog = []entry{
	genieCodeEntry,
	bundlesEntry,
	appsEntry,
}

// Select collects the local CLI state, filters the card catalog to eligible
// cards, and picks one at random. Returns nil if no card is eligible.
func Select(ctx context.Context, opts Options) *landing.Card {
	c := probeContext(ctx, opts)
	return selectFrom(catalog, c, rand.IntN)
}

func probeContext(ctx context.Context, opts Options) cardContext {
	_, lookErr := exec.LookPath(genieCodeBinary)
	return cardContext{
		goos:          runtime.GOOS,
		profile:       strings.TrimSpace(opts.Profile),
		workspace:     opts.Workspace,
		agentDisabled: skills.AgentFeaturesDisabled(ctx),
		hasGenie:      lookErr == nil,
		inBundle:      inBundleDir(ctx),
	}
}

// inBundleDir reports whether the active directory is inside a Databricks
// bundle project. When DATABRICKS_BUNDLE_ROOT is set to a non-empty path, only
// that directory is checked (matching bundle/root.go); otherwise parent
// directories are walked from the working directory for config.FileNames.
func inBundleDir(ctx context.Context) bool {
	if root, ok := bundleenv.Root(ctx); ok && root != "" {
		_, err := config.FileNames.FindInPath(root)
		return err == nil
	}
	wd, err := os.Getwd()
	if err != nil {
		return false
	}
	for _, file := range config.FileNames {
		if _, err := folders.FindDirWithLeaf(wd, file); err == nil {
			return true
		}
	}
	return false
}

func selectFrom(entries []entry, c cardContext, pick func(int) int) *landing.Card {
	eligible := make([]entry, 0, len(entries))
	for _, e := range entries {
		if e.eligible(c) {
			eligible = append(eligible, e)
		}
	}
	if len(eligible) == 0 {
		return nil
	}
	return eligible[pick(len(eligible))].build(c)
}

func shellPrompt(goos string) string {
	if goos == "windows" {
		return "PS>"
	}
	return "$"
}

// profileFlag formats ` -p <quoted-profile>` for the target OS shell. Empty
// and "DEFAULT" profiles omit the flag. It returns ok=false when profile cannot
// be safely quoted for goos, so callers avoid emitting a command targeting the
// wrong profile.
func profileFlag(goos, profile string) (string, bool) {
	p := strings.TrimSpace(profile)
	if p == "" || p == defaultProfileName {
		return "", true
	}
	quoted, ok := shellquote.Arg(goos, p)
	if !ok {
		return "", false
	}
	return " -p " + quoted, true
}

func hasQuotableProfile(c cardContext) bool {
	_, ok := profileFlag(c.goos, c.profile)
	return ok
}
