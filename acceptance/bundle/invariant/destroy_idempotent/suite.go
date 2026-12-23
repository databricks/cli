// Package destroyidempotent checks that "bundle destroy" succeeds a second time, from the state
// before the first destroy.
package destroyidempotent

import (
	"os"
	"path/filepath"

	"github.com/databricks/cli/acceptance/bundle/invariant"
	"github.com/databricks/cli/internal/testutil"
	"github.com/stretchr/testify/require"
)

func init() {
	invariant.Register("destroy_idempotent", run)
}

// run checks that a destroy is idempotent: after a destroy succeeds, restoring the state from
// before it and destroying again must succeed even though the resources are already gone.
func run(v invariant.Variant) {
	// Every config names its bundle test-bundle-$UNIQUE_NAME, and the root path follows the
	// default ~/.bundle/<name>/<target> template with target default.
	bundleName := "test-bundle-" + v.UniqueName()
	rootPath := "/Workspace/Users/" + v.CurrentUser() + "/.bundle/" + bundleName + "/default"

	// Only READPLAN=1 plans first, to exercise the saved-plan deploy; otherwise the deploy
	// plans on its own.
	deployArgs := []string{"bundle", "deploy"}
	if v.ReadPlan() {
		deployArgs = append(deployArgs, "--plan", invariant.WritePlanFile(v, "plan_initial.json"))
	}
	v.MustCLI(deployArgs...)

	// Snapshot the deploy state before anything is destroyed.
	dotDatabricks := filepath.Join(v.TmpDir(), ".databricks")
	backupDir := filepath.Join(v.TmpDir(), ".databricks.backup")
	testutil.CopyDirectory(v.T(), dotDatabricks, backupDir)

	v.MustCLI("bundle", "destroy", "--auto-approve")

	// Restore the state from before the destroy; the resources are already gone from the
	// server, so the next destroy must handle "already gone" idempotently.
	require.NoError(v.T(), os.RemoveAll(dotDatabricks))
	require.NoError(v.T(), os.Rename(backupDir, dotDatabricks))

	// Recreate the root path the first destroy deleted, so the second gets past the "no active
	// deployment" check and really runs the deletions again.
	v.MustCLI("workspace", "mkdirs", rootPath)
	v.MustCLI("bundle", "destroy", "--auto-approve")
}
