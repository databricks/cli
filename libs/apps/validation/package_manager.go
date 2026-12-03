package validation

import (
	"context"

	"github.com/databricks/cli/libs/apps/pkgmanager"
	"github.com/databricks/cli/libs/log"
)

// DetectPackageManager selects the package manager with pkgmanager.Detect, defaulting to
// npm, and warns about the lockfiles it ignores. The selected manager must be installed
// to run validation.
func DetectPackageManager(ctx context.Context, workDir string) (string, error) {
	npm, err := pkgmanager.Resolve("npm")
	if err != nil {
		return "", err
	}
	d, err := pkgmanager.Detect(ctx, workDir, npm)
	if err != nil {
		return "", err
	}
	for _, name := range d.Unsupported {
		log.Warnf(ctx, "ignoring unsupported lockfile %s; apps validation uses npm or pnpm", name)
	}
	for _, name := range d.Ignored {
		log.Warnf(ctx, "found conflicting package managers; using %s from %s and ignoring %s", d.Manager.Name, d.Source, name)
	}
	return d.Manager.Name, nil
}
