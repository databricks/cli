// Package sandboxcli builds the generated sandbox commands for SDK comparisons.
package sandboxcli

import (
	"context"
	"path/filepath"

	"github.com/databricks/cli/acceptance/internal"
)

func init() {
	internal.RegisterFixture("sandboxcli", internal.Fixture{
		Run: run,
		Sources: []string{
			"acceptance/fixtures/sandboxcli/",
			"acceptance/internal/sandboxcli/",
		},
	})
}

func run(
	ctx context.Context, fx *internal.FixtureContext,
) (internal.FixtureExports, error) {
	cli := filepath.Join(fx.CacheDir, "databricks"+internal.ExeSuffix)
	err := fx.GoBuild(ctx, fx.TestRoot, cli, nil, nil, "./internal/sandboxcli")
	return internal.FixtureExports{Env: []string{"CLI=" + cli}}, err
}
