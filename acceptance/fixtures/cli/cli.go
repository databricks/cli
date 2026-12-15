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

var Fixture = internal.Fixture{Run: run}

func run(ctx context.Context, fx *internal.FixtureContext) (internal.FixtureExports, error) {
	var cli, version string
	var err error
	if fx.Getenv("CMD_SERVER_URL") != "" {
		// -inprocess: the test process runs the CLI and callserver.py forwards commands to it.
		cli = filepath.Join(fx.TestRoot, "bin", "callserver.py")
		version = build.GetInfo().Version
	} else {
		switch {
		case fx.Getenv("ACC_CLIPATH") != "":
			cli = fx.Getenv("ACC_CLIPATH")
		case fx.Getenv("ACC_USEVERSION") != "":
			v := fx.Getenv("ACC_USEVERSION")
			cli, err = oldcli.Download(ctx, v, filepath.Join(fx.CacheDir, v))
		default:
			cli = filepath.Join(fx.CacheDir, "databricks"+internal.ExeSuffix)
			var flags []string
			if fx.Getenv("CLI_GOCOVERDIR") != "" {
				flags = append(flags, "-cover")
			}
			err = fx.GoBuild(ctx, filepath.Dir(fx.TestRoot), cli, nil, flags, ".")
		}
		if err != nil {
			return internal.FixtureExports{}, err
		}
		version, err = cliVersion(ctx, fx, cli)
		if err != nil {
			return internal.FixtureExports{}, err
		}
	}
	return internal.FixtureExports{
		Env: []string{"CLI=" + cli},
		// A dev build is "1.2.0-dev+<git sha>"; the [CLI_VERSION]+sha repl in
		// acceptance/test.toml drops the sha, so fixture data that stores the bare version
		// is normalized as well.
		Repls: []internal.FixtureRepl{{Literal: strings.SplitN(version, "+", 2)[0], New: "[CLI_VERSION]"}},
	}, nil
}

func cliVersion(ctx context.Context, fx *internal.FixtureContext, cli string) (string, error) {
	cmd := exec.CommandContext(ctx, cli, "version")
	cmd.Env = fx.Env
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	// Only stdout is parsed: a -cover binary warns on stderr when GOCOVERDIR is not set.
	cmd.Stderr = fx.Output
	if err := cmd.Run(); err != nil {
		return "", err
	}
	return strings.TrimPrefix(strings.TrimSpace(stdout.String()), "Databricks CLI v"), nil
}
