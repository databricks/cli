// Package wheel provides the databricks-bundles wheel, for the Python support tests: built
// from python/, or the one -wheelpath selects.
package wheel

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"

	"github.com/databricks/cli/acceptance/internal"
)

// python/, which the wheel is built from, is not a source, so a change there selects no test.
// As a source it would also have tools/testmask start the PR cloud run for every change to
// the Python package.
var Fixture = internal.Fixture{
	Run:     run,
	Uses:    regexp.MustCompile(`\bDATABRICKS_BUNDLES_WHEEL\b`),
	Sources: []string{"acceptance/fixtures/wheel/"},
}

func init() {
	internal.RegisterFixture("wheel", Fixture)
}

func run(ctx context.Context, fx *internal.FixtureContext) (internal.FixtureExports, error) {
	if path := fx.Getenv("ACC_WHEELPATH"); path != "" {
		return internal.FixtureExports{Env: []string{"DATABRICKS_BUNDLES_WHEEL=" + path}}, nil
	}
	// Built into a new directory and moved into place, so a run in parallel never sees a partial one.
	tmp := filepath.Join(fx.CacheDir, fmt.Sprintf("tmp.%d", os.Getpid()))
	defer os.RemoveAll(tmp)
	err := fx.Run(ctx, filepath.Join(fx.TestRoot, "..", "python"), nil, "uv", "build", "-q", "--wheel", "--no-index", "--out-dir", tmp)
	if err != nil {
		return internal.FixtureExports{}, err
	}
	wheels, err := filepath.Glob(filepath.Join(tmp, "*.whl"))
	if err != nil {
		return internal.FixtureExports{}, err
	}
	if len(wheels) != 1 {
		return internal.FixtureExports{}, fmt.Errorf("expected one wheel in %s, found %d", tmp, len(wheels))
	}
	path := filepath.Join(fx.CacheDir, filepath.Base(wheels[0]))
	if err := os.Rename(wheels[0], path); err != nil {
		return internal.FixtureExports{}, err
	}
	// Wheels of earlier versions stay behind after a version change; the tests get the
	// exact path, so this only keeps the cache from growing.
	old, _ := filepath.Glob(filepath.Join(fx.CacheDir, "databricks_bundles-*.whl"))
	for _, p := range old {
		if p != path {
			_ = os.Remove(p)
		}
	}
	return internal.FixtureExports{Env: []string{"DATABRICKS_BUNDLES_WHEEL=" + path}}, nil
}
