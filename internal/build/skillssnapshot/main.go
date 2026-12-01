// Command skillssnapshot fills the bundled skills snapshot that libs/skills
// embeds. The release build runs it as a goreleaser before hook, so the binaries
// it compiles carry the skills release that is current when they are built.
// Development builds and goreleaser snapshot builds (main CI) do not fill it.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"github.com/databricks/cli/libs/env"
)

// fallbackVersionEnv is exported by the release workflow after it resolves the
// latest skills release once, and goreleaser links the same value into the
// binary as its skills fallback. Filling from it keeps the snapshot and the
// fallback on one release.
const fallbackVersionEnv = "DATABRICKS_SKILLS_FALLBACK_VERSION"

// snapshotDir is the folder libs/skills embeds. The command runs from the
// repository root.
const snapshotDir = "libs/skills/snapshot"

func main() {
	ref := flag.String("ref", "", "skills release tag to bundle (default: v$DATABRICKS_SKILLS_FALLBACK_VERSION when set, else the latest release)")
	skip := flag.Bool("skip", false, "leave the snapshot as it is, for goreleaser snapshot builds")
	flag.Parse()

	ctx := context.Background()
	if err := run(ctx, snapshotDir, *ref, env.Get(ctx, "GITHUB_TOKEN"), *skip); err != nil {
		fmt.Fprintln(os.Stderr, "fill skills snapshot:", err)
		os.Exit(1)
	}
}

// run fills dir unless skip is set. A skipped run makes no request and does not
// touch dir.
func run(ctx context.Context, dir, ref, token string, skip bool) error {
	if skip {
		fmt.Fprintln(os.Stderr, "Snapshot build: keeping the placeholder skills snapshot")
		return nil
	}
	// The variable holds a bare version; release tags carry a "v" prefix. It is
	// empty when the workflow did not resolve a release (a rebuild of a tag
	// that skips that step, or a lookup that failed open); the fill then looks
	// up the latest release itself.
	if v := env.Get(ctx, fallbackVersionEnv); ref == "" && v != "" {
		ref = "v" + v
	}
	bundled, err := fillSnapshot(ctx, dir, ref, token)
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "Bundled skills release %s in %s\n", bundled, dir)
	return nil
}
