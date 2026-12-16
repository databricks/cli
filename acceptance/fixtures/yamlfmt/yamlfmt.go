// Package yamlfmt provides yamlfmt for bin/yamlcheck.py, at the version tools/go.mod pins.
package yamlfmt

import (
	"context"
	"path/filepath"
	"regexp"

	"github.com/databricks/cli/acceptance/internal"
)

var Fixture = internal.Fixture{Run: run, Uses: regexp.MustCompile(`\byamlcheck\.py\b|\bYAMLFMT\b`)}

func run(ctx context.Context, fx *internal.FixtureContext) (internal.FixtureExports, error) {
	path := filepath.Join(fx.CacheDir, "yamlfmt"+internal.ExeSuffix)
	err := fx.GoBuild(ctx, filepath.Join(fx.TestRoot, "..", "tools"), path, nil, nil, "github.com/google/yamlfmt/cmd/yamlfmt")
	return internal.FixtureExports{Env: []string{"YAMLFMT=" + path}}, err
}
