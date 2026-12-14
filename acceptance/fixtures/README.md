# Acceptance test fixtures

A fixture prepares something that tests need and that is too slow, or needs too much of
the host, to do in every test: building the CLI, the databricks-bundles wheel or a helper
binary, or downloading an old CLI release. Each directory here is one fixture, named after
the directory.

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

`fixture.sh` runs with `bash -euo pipefail` from the fixture's directory, with the
environment of the `go test` process, `TESTROOT` (the `acceptance` directory) and
`acceptance/bin` on `PATH`. It has no network sandbox. These variables tell it where to
put things and what to export:

- `FIXTURE_CACHE_DIR`: the fixture's cache directory, `acceptance/build/<os>_<arch>/fixtures/<name>`
  (one per `Vary` value). It is kept between runs, so put the artifacts there and reuse
  what an earlier run left: a download that is already there, or a binary that `go build`
  finds up to date and does not link again. Write a file you replace (rather than
  rebuild) next to its final name and move it into place: another `go test` process may
  be reading it.
- `FIXTURE_ENV`: append `NAME=VALUE` lines to set variables in the tests. A value that is
  an absolute path is replaced with `[NAME]` in their output. A test's own `Env` comes
  later, so it can override an export or refer to it.
- `FIXTURE_PATH`: append a directory to put it first on the tests' `PATH`.
- `ACC_REPLS`: `add_repl.py VALUE NAME` adds an output replacement for the tests.

`../lib.sh` has helpers, such as `go_build`.

## Variants

A fixture that depends on a variable a test sets (in `Env` or `EnvMatrix`) lists it in
`fixture.toml`:

```toml
Vary = ["UV_PYTHON"]
```

It then runs once per value of the variable among the tests that need it, with the value in
its environment and a separate `FIXTURE_CACHE_DIR`. A variable that is the same for the whole
run, such as `CLOUD_ENV`, needs no `Vary`: the fixture reads it directly.
