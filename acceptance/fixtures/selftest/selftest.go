// Package selftest exercises every kind of export for acceptance/selftest/fixtures.
package selftest

import (
	"context"
	"path/filepath"
	"regexp"

	"github.com/databricks/cli/acceptance/internal"
	"github.com/databricks/cli/libs/atomicfile"
)

// One instance per value of SELFTEST_VARIANT in the dependent test's environment.
var Fixture = internal.Fixture{
	Vary:    []string{"SELFTEST_VARIANT"},
	Run:     run,
	Uses:    regexp.MustCompile(`\bSELFTEST_(FILE|PLAIN)\b|\bselftest-fixture-tool\b`),
	Sources: []string{"acceptance/fixtures/selftest/"},
}

func init() {
	internal.RegisterFixture("selftest", Fixture)
}

func run(ctx context.Context, fx *internal.FixtureContext) (internal.FixtureExports, error) {
	file := filepath.Join(fx.CacheDir, "variant.txt")
	if err := atomicfile.Write(file, []byte(fx.Getenv("SELFTEST_VARIANT")+"\n"), 0o644); err != nil {
		return internal.FixtureExports{}, err
	}
	bin := filepath.Join(fx.CacheDir, "bin")
	tool := []byte("#!/bin/bash\necho \"tool from fixture\"\n")
	if err := atomicfile.Write(filepath.Join(bin, "selftest-fixture-tool"), tool, 0o755, atomicfile.MkDir(0o755)); err != nil {
		return internal.FixtureExports{}, err
	}
	return internal.FixtureExports{
		Env: []string{
			"SELFTEST_FILE=" + file,
			// Not a path, so not replaced in the output.
			"SELFTEST_PLAIN=plain value",
		},
		Path:  []string{bin},
		Repls: []internal.FixtureRepl{{Literal: "literal-from-fixture", New: "[FIXTURE_LITERAL]"}},
	}, nil
}
