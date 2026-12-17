# Acceptance test fixtures

A fixture prepares something that tests need and that is too slow, or needs too much of
the host, to do in every test: building the CLI, the databricks-bundles wheel or a helper
binary, or downloading an old CLI release. Each fixture is a Go package here that
registers itself, from `init`, under the name that `test.toml` uses; `fixtures.go` imports
them all.

A test subscribes to fixtures in `test.toml`. Like other maps there, `Fixtures` is
inherited, and a child can drop what a parent enables:

```toml
Fixtures.wheel = true
```

`acceptance/test.toml` enables `cli` for every test.

The harness runs only the fixtures of the tests that run. A fixture starts when the first
test that needs it does, and runs at most once per run, in the background, at the same
time as other fixtures and as the tests that do not need it. A test starts once its
fixtures are done; its `Timeout` does not include the wait. A fixture that fails fails
every test that subscribed to it. The first such test prints the fixture's output.

## Writing a fixture

A fixture is an `internal.Fixture`, whose `Run` gets an `internal.FixtureContext` and returns
what the tests get:

```go
var Fixture = internal.Fixture{Run: run}

func init() {
	internal.RegisterFixture("yamlfmt", Fixture)
}

func run(ctx context.Context, fx *internal.FixtureContext) (internal.FixtureExports, error) {
	path := filepath.Join(fx.CacheDir, "yamlfmt"+internal.ExeSuffix)
	err := fx.GoBuild(ctx, filepath.Join(fx.TestRoot, "..", "tools"), path, nil, nil, "github.com/google/yamlfmt/cmd/yamlfmt")
	return internal.FixtureExports{Env: []string{"YAMLFMT=" + path}}, err
}
```

It runs in the `go test` process, with `fx.Env` as the environment of the commands it runs
(`fx.Run`, `fx.GoBuild`): the environment of the process before the harness sandboxed
`HOME`. What the commands print goes to `fx.Output`, which the first dependent test shows
when the fixture fails.

- `fx.CacheDir` is the fixture's own directory, `acceptance/build/<os>_<arch>/fixtures/<name>` (one per
  `Vary` value). It is kept between runs, so put the artifacts there and reuse what an
  earlier run left: a download that is already there, or a binary that `go build` finds up
  to date and does not link again. Write a file you replace (rather than rebuild) with
  `atomicfile.Write` from `libs/atomicfile`: another `go test` process may be reading it.
- `Env` sets variables in the tests. A value that is an absolute path is replaced with
  `[NAME]` in their output. A test's own `Env` comes later, so it can override an export or
  refer to it.
- `Path` puts directories first on the tests' `PATH`.
- `Repls` adds output replacements for the tests.

Set `Uses` to a pattern that matches a script that uses the fixture, such as the name of
its tool or of a variable it exports. A test whose scripts (with the `script.prepare` files
it inherits) match it but that does not subscribe fails before it runs, with the line to
add to `test.toml`.

Set `Sources` to the directories, relative to the repository root and ending in `/`, that the
fixture is implemented in or builds, such as its package and `acceptance/internal/<tool>/`.
A change under one makes the changed-test selection (`DATABRICKS_TEST_SELECT_CHANGED`) pick
the tests that subscribe to the fixture. Tests (`_test.go`), docs (`.md`) and `testdata/` in a
source directory don't count. An invariant test whose own scripts don't match the fixture's
`Uses` runs only the configs whose files do. On a cloud run the limit counts only the test
dirs the run doesn't skip. A source outside `acceptance/` (only the wheel's
`python/databricks/`) needs a rule in `tools/testmask` (`wheelSourcesPrefix`) and an entry in
the allowlist of `TestSourcesExist`.

## Variants

A fixture that depends on a variable a test sets (in `Env` or `EnvMatrix`) lists it in `Vary`:

```go
var Fixture = internal.Fixture{Vary: []string{"UV_PYTHON"}, Run: run}
```

It then runs once per value of the variable among the tests that need it, with the value in
`fx.Env` and a separate `fx.CacheDir`. A variable that is the same for the whole run, such
as `CLOUD_ENV`, needs no `Vary`: the fixture reads it with `fx.Getenv`.
