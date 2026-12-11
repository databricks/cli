package env

import "context"

// AutoDeployResultFileVariable names the file that `bundle deploy` writes its deployment ID, created
// version name, error class, and error code to for the auto-deploy runner. The runner must pass a
// path that does not exist yet and lies outside the bundle's sync root: a stale file would be read
// as this run's result if the CLI never wrote one, and a file inside the bundle gets synced.
const AutoDeployResultFileVariable = "DATABRICKS_AUTO_DEPLOY_RESULT_FILE"

// AutoDeployResultFile returns the path to write the deploy result to.
func AutoDeployResultFile(ctx context.Context) (string, bool) {
	return get(ctx, []string{
		AutoDeployResultFileVariable,
	})
}
