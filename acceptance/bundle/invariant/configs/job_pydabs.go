package configs

import (
	"os"
	"path/filepath"

	"github.com/databricks/cli/acceptance/bundle/invariant"
	"github.com/stretchr/testify/require"
)

func init() {
	invariant.RegisterConfigHooks("job_pydabs_10_tasks.yml.tmpl", invariant.ConfigHooks{Init: jobPydabsInit})
}

// The config loads its resources with databricks-bundles from the .venv beside it
// (python.venv_path). One venv shared by all variants saves creating one per variant; a
// variant gets a venv of its own only where the symlink fails (Windows without the privilege).
func jobPydabsInit(v invariant.Variant) {
	sharedVenv, err := v.SharedVenv()
	require.NoError(v.T(), err)
	dstVenv := filepath.Join(v.TmpDir(), ".venv")
	if err := os.Symlink(sharedVenv, dstVenv); err != nil {
		require.NoError(v.T(), v.CreateVenv(dstVenv))
	}
}
