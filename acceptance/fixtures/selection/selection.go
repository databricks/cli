// Package selection provides the test selection command, so a test can run it the way a
// developer does. Built here rather than run with "go run" from a test: tests run with a
// sandboxed HOME, which has no module cache, so building inside one fails to resolve imports.
package selection

import (
	"context"
	"path/filepath"
	"regexp"

	"github.com/databricks/cli/acceptance/internal"
)

var Fixture = internal.Fixture{
	Run:  run,
	Uses: regexp.MustCompile(`\bSELECTION\b`),
	// The selection it builds reads the Sources of every registered fixture, and the test
	// configs through the harness package.
	Sources: []string{"acceptance/fixtures/", "acceptance/internal/"},
}

func init() {
	internal.RegisterFixture("selection", Fixture)
}

func run(ctx context.Context, fx *internal.FixtureContext) (internal.FixtureExports, error) {
	path := filepath.Join(fx.CacheDir, "selection"+internal.ExeSuffix)
	err := fx.GoBuild(ctx, fx.TestRoot, path, nil, nil, "./internal/selection/cmd")
	return internal.FixtureExports{Env: []string{"SELECTION=" + path}}, err
}
