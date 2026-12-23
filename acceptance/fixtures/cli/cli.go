// Package cli provides the CLI under test: built from this checkout, or the one the
// harness flags select.
package cli

import (
	"bytes"
	"context"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/databricks/cli/acceptance/fixtures/oldcli"
	"github.com/databricks/cli/acceptance/internal"
	"github.com/databricks/cli/internal/build"
)

// No Sources: every test subscribes, so a change to this package would select every test
// and leave no room in the limit for the tests a branch changed.
var Fixture = internal.Fixture{Run: run}

func run(
	ctx context.Context, fx *internal.FixtureContext,
) (internal.FixtureExports, error) {
	if fx.Getenv("CMD_SERVER_URL") != "" {
		// -inprocess: the test process runs the CLI and callserver.py forwards commands to it.
		cli := filepath.Join(fx.TestRoot, "bin", "callserver.py")
		return exports(cli, build.GetInfo().Version), nil
	}
	if cli := fx.Getenv("ACC_CLIPATH"); cli != "" {
		return binaryExports(ctx, fx, cli)
	}
	if v := fx.Getenv("ACC_USEVERSION"); v != "" {
		cli, err := oldcli.Download(ctx, v, filepath.Join(fx.CacheDir, v))
		if err != nil {
			return internal.FixtureExports{}, err
		}
		return binaryExports(ctx, fx, cli)
	}
	return Build(ctx, fx, ".")
}

// Build exports a CLI built from pkg with coverage and version replacements.
func Build(
	ctx context.Context, fx *internal.FixtureContext, pkg string,
) (internal.FixtureExports, error) {
	cli := filepath.Join(fx.CacheDir, "databricks"+internal.ExeSuffix)
	var flags []string
	if fx.Getenv("CLI_GOCOVERDIR") != "" {
		flags = append(flags, "-cover")
	}
	if err := fx.GoBuild(ctx, filepath.Dir(fx.TestRoot), cli, nil, flags, pkg); err != nil {
		return internal.FixtureExports{}, err
	}
	return binaryExports(ctx, fx, cli)
}

func exports(cli, version string) internal.FixtureExports {
	return internal.FixtureExports{
		Env:   []string{"CLI=" + cli},
		Repls: versionRepls(version),
	}
}

func init() {
	internal.RegisterFixture("cli", Fixture)
}

func binaryExports(
	ctx context.Context, fx *internal.FixtureContext, cli string,
) (internal.FixtureExports, error) {
	cmd := exec.CommandContext(ctx, cli, "version")
	cmd.Env = fx.Env
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	// Only stdout is parsed: a -cover binary warns on stderr when GOCOVERDIR is not set.
	cmd.Stderr = fx.Output
	if err := cmd.Run(); err != nil {
		return internal.FixtureExports{}, err
	}
	version := strings.TrimPrefix(strings.TrimSpace(stdout.String()), "Databricks CLI v")
	return exports(cli, version), nil
}

func versionRepls(version string) []internal.FixtureRepl {
	repls := []internal.FixtureRepl{{Literal: version, New: "[CLI_VERSION]"}}
	// Also replace the base version without build metadata (e.g. "0.0.0-dev" when
	// version is "0.0.0-dev+abc123"), so fixture data that stores a bare version
	// string is also normalized.
	if base, _, found := strings.Cut(version, "+"); found {
		repls = append(repls, internal.FixtureRepl{Literal: base, New: "[CLI_VERSION]"})
	}
	return repls
}
