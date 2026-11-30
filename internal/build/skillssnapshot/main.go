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

// snapshotDir is the folder libs/skills embeds. The command runs from the
// repository root.
const snapshotDir = "libs/skills/snapshot"

func main() {
	ref := flag.String("ref", "", "skills release tag to bundle (default: the latest release)")
	skip := flag.Bool("skip", false, "leave the snapshot as it is, for goreleaser snapshot builds")
	flag.Parse()

	ctx := context.Background()
	if *skip {
		fmt.Fprintln(os.Stderr, "Snapshot build: keeping the placeholder skills snapshot")
		return
	}
	bundled, err := fillSnapshot(ctx, snapshotDir, *ref, env.Get(ctx, "GITHUB_TOKEN"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "fill skills snapshot:", err)
		os.Exit(1)
	}
	fmt.Fprintf(os.Stderr, "Bundled skills release %s in %s\n", bundled, snapshotDir)
}
