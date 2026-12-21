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

func run(v invariant.Variant) {
	defer v.SetupWithCleanup()()

	bundleName := "test-bundle-" + v.UniqueName()
	statePath := "/Workspace/Users/" + v.CurrentUser() + "/.bundle/" + bundleName + "/default/state"

	deployArgs := []string{"bundle", "deploy"}
	if v.ReadPlan() {
		deployArgs = append(deployArgs, "--plan", invariant.WritePlanFile(v, "plan_initial.json"))
	}
	v.MustCLI(deployArgs...)

	dotDatabricks := filepath.Join(v.TmpDir(), ".databricks")
	backupDir := filepath.Join(v.TmpDir(), ".databricks.backup")
	testutil.CopyDirectory(v.T(), dotDatabricks, backupDir)

	emptyConfig := fmt.Sprintf("bundle:\n  name: %s\n\nresources: {}\n", bundleName)
	require.NoError(v.T(), os.WriteFile(filepath.Join(v.TmpDir(), "databricks.yml"), []byte(emptyConfig), 0o600))

	deleteArgs := []string{"bundle", "deploy", "--auto-approve"}
	if v.ReadPlan() {
		deleteArgs = append(deleteArgs, "--plan", invariant.WritePlanFile(v, "plan_delete.json"))
	}
	v.MustCLI(deleteArgs...)

	require.NoError(v.T(), os.RemoveAll(dotDatabricks))
	require.NoError(v.T(), os.Rename(backupDir, dotDatabricks))

	v.MustCLI("workspace", "delete", "--recursive", statePath)

	delete2Args := []string{"bundle", "deploy", "--auto-approve"}
	if v.ReadPlan() {
		delete2Args = append(delete2Args, "--plan", invariant.WritePlanFile(v, "plan_delete2.json"))
	}
	v.MustCLI(delete2Args...)
}
