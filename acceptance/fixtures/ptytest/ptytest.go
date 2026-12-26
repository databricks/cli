// Package ptytest provides ptytest, which drives the programs of the terminal tests (see
// acceptance/internal/ptytest/README.md). It builds on every platform: on Windows the
// binary fails at start, which is a clearer error than a missing binary.
package ptytest

import (
	"context"
	"path/filepath"
	"regexp"

	"github.com/databricks/cli/acceptance/internal"
)

var Fixture = internal.Fixture{
	Run:     run,
	Uses:    regexp.MustCompile(`\bptytest\b`),
	Sources: []string{"acceptance/fixtures/ptytest/", "acceptance/internal/ptytest/"},
}

func init() {
	internal.RegisterFixture("ptytest", Fixture)
}

func run(ctx context.Context, fx *internal.FixtureContext) (internal.FixtureExports, error) {
	err := fx.GoBuild(ctx, fx.TestRoot, filepath.Join(fx.CacheDir, "ptytest"+internal.ExeSuffix), nil, nil, "./internal/ptytest")
	return internal.FixtureExports{Path: []string{fx.CacheDir}}, err
}
