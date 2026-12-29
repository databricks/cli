// Package yamlfmt provides yamlfmt for bin/yamlcheck.py, at the version tools/go.mod pins.
package yamlfmt

import (
	"context"
	"path/filepath"
	"regexp"

	"github.com/databricks/cli/acceptance/internal"
)

// tools/go.mod, which pins the version, is not a source: the changed-test selection only
// goes by files under acceptance/, which tools/testmask already runs the cloud tests for.
var Fixture = internal.Fixture{
	Run:     run,
	Uses:    regexp.MustCompile(`\byamlcheck\.py\b|\bYAMLFMT\b`),
	Sources: []string{"acceptance/fixtures/yamlfmt/"},
}

func init() {
	internal.RegisterFixture("yamlfmt", Fixture)
}

func run(ctx context.Context, fx *internal.FixtureContext) (internal.FixtureExports, error) {
	path := filepath.Join(fx.CacheDir, "yamlfmt"+internal.ExeSuffix)
	err := fx.GoBuild(ctx, filepath.Join(fx.TestRoot, "..", "tools"), path, nil, nil, "github.com/google/yamlfmt/cmd/yamlfmt")
	return internal.FixtureExports{Env: []string{"YAMLFMT=" + path}}, err
}
