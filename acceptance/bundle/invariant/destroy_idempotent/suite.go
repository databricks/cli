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

func run(v invariant.Variant) {
	defer v.SetupWithCleanup()()

	bundleName := "test-bundle-" + v.UniqueName()
	rootPath := "/Workspace/Users/" + v.CurrentUser() + "/.bundle/" + bundleName + "/default"

	deployArgs := []string{"bundle", "deploy"}
	if v.ReadPlan() {
		deployArgs = append(deployArgs, "--plan", invariant.WritePlanFile(v, "plan_initial.json"))
	}
	v.MustCLI(deployArgs...)

	dotDatabricks := filepath.Join(v.TmpDir(), ".databricks")
	backupDir := filepath.Join(v.TmpDir(), ".databricks.backup")
	testutil.CopyDirectory(v.T(), dotDatabricks, backupDir)

	v.MustCLI("bundle", "destroy", "--auto-approve")

	require.NoError(v.T(), os.RemoveAll(dotDatabricks))
	require.NoError(v.T(), os.Rename(backupDir, dotDatabricks))

	v.MustCLI("workspace", "mkdirs", rootPath)
	v.MustCLI("bundle", "destroy", "--auto-approve")
}
