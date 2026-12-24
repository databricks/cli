// Package deleteidempotent checks that deleting all resources by a deploy succeeds a second time,
// from the state before the first delete.
package deleteidempotent

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/databricks/cli/acceptance/bundle/invariant"
	"github.com/databricks/cli/internal/testutil"
	"github.com/stretchr/testify/require"
)

func init() {
	invariant.Register("delete_idempotent", run)
}

// run checks that deleting resources by removing them from the config is idempotent: after a
// delete succeeds, restoring the state from before it and deploying again must succeed even
// though the resources are already gone.
func run(v invariant.Variant) {
	// Every config names its bundle test-bundle-$UNIQUE_NAME, and the root and state paths follow
	// the default ~/.bundle/<name>/<target> template with target default.
	bundleName := "test-bundle-" + v.UniqueName()
	statePath := "/Workspace/Users/" + v.CurrentUser() + "/.bundle/" + bundleName + "/default/state"

	// Only READPLAN=1 plans first, to exercise the saved-plan deploy; otherwise each deploy
	// plans on its own.
	deployArgs := []string{"bundle", "deploy"}
	if v.ReadPlan() {
		deployArgs = append(deployArgs, "--plan", invariant.WritePlanFile(v, "plan_initial.json"))
	}
	v.MustCLI(deployArgs...)

	// Snapshot the deploy state before anything is deleted.
	dotDatabricks := filepath.Join(v.TmpDir(), ".databricks")
	backupDir := filepath.Join(v.TmpDir(), ".databricks.backup")
	testutil.CopyDirectory(v.T(), dotDatabricks, backupDir)

	// An empty resources map, so the next deploy deletes everything.
	emptyConfig := fmt.Sprintf("bundle:\n  name: %s\n\nresources: {}\n", bundleName)
	require.NoError(v.T(), os.WriteFile(filepath.Join(v.TmpDir(), "databricks.yml"), []byte(emptyConfig), 0o600))

	deleteArgs := []string{"bundle", "deploy", "--auto-approve"}
	if v.ReadPlan() {
		deleteArgs = append(deleteArgs, "--plan", invariant.WritePlanFile(v, "plan_delete.json"))
	}
	v.MustCLI(deleteArgs...)

	// Restore the state from before the delete; the resources are already gone from the
	// server, so the next delete must handle "already gone" idempotently.
	require.NoError(v.T(), os.RemoveAll(dotDatabricks))
	require.NoError(v.T(), os.Rename(backupDir, dotDatabricks))

	// Remove the remote state the delete just wrote. With it, AlwaysPull would take the remote
	// state as newer and overwrite the restored local one; without it, the local state is the only
	// one, so the next plan really deletes again what the server has already removed.
	v.MustCLI("workspace", "delete", "--recursive", statePath)

	delete2Args := []string{"bundle", "deploy", "--auto-approve"}
	if v.ReadPlan() {
		delete2Args = append(delete2Args, "--plan", invariant.WritePlanFile(v, "plan_delete2.json"))
	}
	v.MustCLI(delete2Args...)
}
