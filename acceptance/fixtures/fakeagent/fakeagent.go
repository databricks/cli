// Package fakeagent provides the stand-ins for the claude, codex, gemini and copilot CLIs
// (see acceptance/cmd/aitools/script.prepare). One binary, copied under each name, since a
// PATH lookup finds a binary by name.
package fakeagent

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"regexp"

	"github.com/databricks/cli/acceptance/internal"
	"github.com/databricks/cli/libs/atomicfile"
)

var Fixture = internal.Fixture{
	Run:     run,
	Uses:    regexp.MustCompile(`\bFAKE_AGENT_DIR\b`),
	Sources: []string{"acceptance/fixtures/fakeagent/", "acceptance/internal/fakeagent/"},
}

func init() {
	internal.RegisterFixture("fakeagent", Fixture)
}

func run(ctx context.Context, fx *internal.FixtureContext) (internal.FixtureExports, error) {
	built := filepath.Join(fx.CacheDir, "fakeagent"+internal.ExeSuffix)
	if err := fx.GoBuild(ctx, fx.TestRoot, built, nil, nil, "./internal/fakeagent"); err != nil {
		return internal.FixtureExports{}, err
	}
	data, err := os.ReadFile(built)
	if err != nil {
		return internal.FixtureExports{}, err
	}
	for _, name := range []string{"claude", "codex", "gemini", "copilot"} {
		path := filepath.Join(fx.CacheDir, name+internal.ExeSuffix)
		if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, data) {
			continue
		}
		// Replaced by a rename: rewriting an executable in place keeps its inode, which macOS
		// may kill on exec.
		if err := atomicfile.Write(path, data, 0o755); err != nil {
			return internal.FixtureExports{}, err
		}
	}
	return internal.FixtureExports{Env: []string{"FAKE_AGENT_DIR=" + fx.CacheDir}}, nil
}
