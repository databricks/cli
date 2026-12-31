// Package fakenpm provides the stand-in for npm, npx and pnpm that the apps init tests
// copy under each name (see acceptance/cmd/apps/init/package_manager/npm). A test's
// sandboxed HOME leaves go build there with empty caches, so it is built here, once.
package fakenpm

import (
	"context"
	"path/filepath"
	"regexp"

	"github.com/databricks/cli/acceptance/internal"
)

var Fixture = internal.Fixture{
	Run:     run,
	Uses:    regexp.MustCompile(`\bFAKE_NPM\b`),
	Sources: []string{"acceptance/fixtures/fakenpm/", "acceptance/cmd/apps/init/package_manager/npm/"},
}

func init() {
	internal.RegisterFixture("fakenpm", Fixture)
}

func run(ctx context.Context, fx *internal.FixtureContext) (internal.FixtureExports, error) {
	path := filepath.Join(fx.CacheDir, "npm"+internal.ExeSuffix)
	err := fx.GoBuild(ctx, fx.TestRoot, path, nil, nil, "./cmd/apps/init/package_manager/npm")
	return internal.FixtureExports{Env: []string{"FAKE_NPM=" + path}}, err
}
