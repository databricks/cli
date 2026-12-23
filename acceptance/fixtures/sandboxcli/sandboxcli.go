// Package sandboxcli builds the generated sandbox commands for SDK comparisons.
package sandboxcli

import (
	"context"
	"errors"

	"github.com/databricks/cli/acceptance/fixtures/cli"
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
	// The public CLI and the in-process server register the handwritten group.
	// Building this checkout instead would falsely report a passing comparison.
	if fx.Getenv("CMD_SERVER_URL") != "" || fx.Getenv("ACC_CLIPATH") != "" ||
		fx.Getenv("ACC_USEVERSION") != "" {
		return internal.FixtureExports{}, errors.New(
			"generated sandbox commands require a source build. " +
				"Run without -inprocess, -clipath or -useversion")
	}
	return cli.Build(ctx, fx, "./acceptance/internal/sandboxcli")
}
