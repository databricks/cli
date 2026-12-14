package validation

import (
	"context"

	"github.com/databricks/cli/libs/apps/packagejson"
	"github.com/databricks/cli/libs/apps/pkgmanager"
	"github.com/databricks/cli/libs/log"
)

// DetectPackageManager selects the package manager with pkgmanager.Detect, defaulting to
// npm, and warns about the lockfiles and declarations it ignores. The selected manager must be installed
// to run validation.
func DetectPackageManager(ctx context.Context, workDir string) (string, error) {
	npm, err := pkgmanager.Resolve("npm")
	if err != nil {
		return "", err
	}
	d, err := pkgmanager.Detect(ctx, workDir, npm, false)
	if err != nil {
		return "", err
	}
	if d.InvalidDeclaration {
		log.Warnf(ctx, "ignoring invalid packageManager in %s; expected a string", packagejson.FileName)
	}
	if d.UnsupportedDeclaration != "" {
		log.Warnf(ctx, "ignoring unsupported packageManager %q in %s; apps validation uses npm or pnpm", d.UnsupportedDeclaration, packagejson.FileName)
	}
	for _, name := range d.Unsupported {
		log.Warnf(ctx, "ignoring unsupported lockfile %s; apps validation uses npm or pnpm", name)
	}
	for _, name := range d.Ignored {
		log.Warnf(ctx, "found conflicting package managers; using %s from %s and ignoring %s", d.Manager.Name, d.Source, name)
	}
	return d.Manager.Name, nil
}
