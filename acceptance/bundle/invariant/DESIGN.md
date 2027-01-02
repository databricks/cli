# Invariant tests: design

How the invariant suites run as parallel, in-process Go tests in `acceptance/invariant_test.go` (`TestInvariant`, `TestInvariantVariants`), and the numbers that motivated moving them off bash. For how to run them and add a config, see README.md.

## Layout

- `acceptance/invariant_test.go`: suite discovery, `TestInvariantVariants`, `TestInvariant` and its scheduling.
- `invariant_runner_test.go`: shared setup, the per-variant environment, CLI calls, config rendering, which runs the config's hooks. Its `variantRun` implements `invariant.Variant`, what a suite gets for one variant.
- `bundle/invariant/invariant.go` (package `invariant`): the `Variant` interface, the suite registry (`Register`, `Lookup`), the config hook registry (`RegisterConfigHooks`, `LookupConfigHooks`) and the plan checks the suites share.
- `bundle/invariant/configs/<config>.go` (package `configs`): the init and cleanup hooks of a config that needs them, registered in the file's `init` under the template's name. `invariant_test.go` imports the package; `TestInvariantConfigsListed` checks that every registered name has a template.
- `bundle/invariant/<suite>/suite.go`: one package per suite (named like the dir without `_` or `-`, e.g. `nodrift`), whose `init` registers it under its dir name. `invariant_test.go` imports them all and runs each dir's variants with the suite registered for it.
- `invariant_tfstate_test.go`: the Terraform state replay `migrate` starts from.
- `invariant_python_test.go`: the bitmap and PyDABs Python workers and the PyDABs cache; the workers themselves are `workers/*.py`, embedded.
- `invariant_util_test.go`: envsubst and env helpers. `invariant_configs_test.go` checks that every resource type has a config and every config runs.

## Design

- **In-process CLI**: Every CLI invocation builds `cmd.New(ctx)` and calls `cli.Execute(ctx, args)` directly in memory with mutex-guarded `syncBuffer` streams for `stdin`, `stdout`, and `stderr`. No compiled `databricks` subprocess or `bash` driver is spawned for the CLI under test.
- **CLI binary (`-clipath`, `-useversion`)**: with either flag, as for `TestAccept`, `runCLI` runs that binary in the bundle dir with the variant's environment instead, against the shared loopback server (as `continue_293` does), and `-wheelpath` replaces `python/` in the pydabs venv and the bitmap worker. What only an in-process run needs is left out: the in-memory server, the transport in `ctx`, the pydabs stub and its worker pool, and the GC setting. The regression report uses this to run the suites against the CLI of main and of the latest release.
- **In-memory testserver (`http.RoundTripper`, zero sockets)**:
  - `testserver.NewInMemory(t)` creates a single shared `*testserver.Server` with `URL: "http://testserver.test"` and named hosts (`http://storage.testserver.test`) without binding TCP listeners.
  - `(*testserver.Server).RoundTripper()` dispatches HTTP requests directly to `withKillRules(..., router, ...)` via a lightweight `inMemResponseWriter` (with `sync.RWMutex` for token/host lookups), rejecting any external host.
  - Per-test `FakeWorkspace` isolation continues to work via unique `DATABRICKS_TOKEN` per variant.
- **Per-variant lifecycle (`invariant.RunSuite`)**: the harness renders the bundle (data files, the config's init hook, `databricks.yml`), runs the suite and cleans up, so a suite only states its invariant. The cleanup runs `bundle destroy` only if the suite deployed something (a `bundle deploy`, another binary's deploy through `ExecCLI`, or `ReplayTFState`), counted before the command runs so a failed deploy is destroyed too, and then the config's cleanup hook. A variant with `READPLAN=1` fails if its suite never calls `ReadPlan`.
- **Private servers (`crashed_*`)**: `RecordNewWorkspace` and `UseReplayedWorkspace` point a variant at a new in-memory server set up like the shared one, recording its workspace or replaying a prefix of a recording into it (`testserver.Server.Replay`). `SetWALStore` swaps the WAL store, so the suite sees each WAL line as it is written. Details are in `crashed.go`.
- **Matrix & config parity**: `TestInvariant` uses `internal.LoadConfig`, `internal.ExpandEnvMatrix`, `getSkipReason`, `buildTestEnv`, and `checkEnvFilters` directly from `test.toml` files, preserving all `INPUT_CONFIG x DMS x READPLAN` variants, `EnvMatrixExclude` rules, `Cloud`/`CloudEnvs`/`CloudSlow` gating, and `ENVFILTER` support.

## Test selection

The suites have a `test.toml` and no `script`, so they are not among the dirs `selection.FindTestDirs` finds; `selection.FindInvariantDirs` finds them, and `selection.TestName` names them `TestInvariant/<suite>`. With that, they select as `TestAccept`'s tests do:
- Changed tests (`DATABRICKS_TEST_SELECT_CHANGED`, `./task local-select`, the PR cloud run): a changed config selects its variants in the suites whose matrix has it (read from the `test.toml` files, since nothing is materialized), a changed file in a suite's dir selects that suite, a changed `.go` file of package `invariant` selects the suites that can reach its code (`invariantCodeUsers`: the names each suite's Go code, the suites it imports, the harness and `configs/` use, followed across the package's files; its `_test.go` files select none), and a changed file anywhere else under `bundle/invariant/` (`configs/*.go`, `data/`, `fixtures/`, `workers/`) selects every suite. The `test.toml` above the suites is the exception: a config added to its list is selected by the config's own change, one variant per suite. `tools/testmask` starts the PR cloud run for any change under `bundle/invariant/` other than a doc (`*.md`), which selects nothing.
- Commit message names: `aws: TestInvariant/no_drift/...`, as `go test` names the subtests. The old `TestAccept/bundle/invariant/<suite>` names select the same suites. A bare `TestAccept` (or `TestAccept/bundle`) selects only what `go test -run TestAccept` runs, not the suites.
- The subset (`TESTS_SELECT_SUBSET_PCT`).
- The regression report (`-regr-main`, `-regr-release`, `runRegression` in `regression_test.go`): it runs `TestAccept` and `TestInvariant` on the changed tests, with this branch's CLI and with each other CLI (see above), and lists the variants of both.

## Fault mode

Fault mode (`-faultcount`, `-faultcountchanged`, `-faultseed`, `-fault`, see `acceptance/internal/request_fault.go`) runs each variant that passes again as subtests `fault_1`, `fault_2`, ... (`TestInvariant/no_drift/DMS=/INPUT_CONFIG=job.yml.tmpl/READPLAN=/fault_1`), through `runFaultRuns`, which `TestAccept` uses too. A fault run is a fresh variant (bundle dir, unique name, token) with one request of its clean run failed, and it must pass the same way: the invariant is the check, as there are no goldens.
- Requests are told apart by the variant's token on the shared server, and named with its unique name and UUIDs replaced, so a fault names the same request in every run.
- The config hooks' commands run in-process with `testserver.NoFaultHeader`, also with `-clipath`, as the Terraform state replay does, so setup is never failed; the `bundle destroy` of the cleanup is the CLI under test and can be.
- The in-memory transport emulates the `reset` and `eof-after` faults: a connection reset, or a body cut short. It is stricter than a socket, where net/http re-sends an idempotent request whose reused connection is reset: in memory the SDK's own retry has to recover it.
- The panic and internal-error check leaves out the lines `SuppressLines` drops in `TestAccept`: a retry warning quotes the injected error.
- `FaultInjection` and `FaultSkip` in the suites' `test.toml` apply as in `TestAccept`; `continue_293` (a pinned released CLI), the `interrupted_*` suites (they fail requests themselves, and a retried fault would change the reference deploy their steps come from) and the `crashed_*` suites (a fault would fail their reference deploy) have `FaultInjection = false`, and `test.toml` lists, per endpoint, the faults the CLI doesn't recover from yet (creates answered with a 500, 502 or 504, cut response bodies, a few lost responses), each a follow-up. With `-faultcountchanged`, only the first 50 changed variants that can fault get its count.
- Without `-parallel`, and when some variant gets fault runs, the pool runs 4 times as many workers: a fault run spends most of its time in the SDK's retry backoff (a second or more).

## How to Run

### Local (in-memory fake server)
```sh
go test ./acceptance -run TestInvariant -count=1
go test ./acceptance -run TestInvariant -race -count=1
go test ./acceptance -run TestInvariantVariants -count=1
```

### Cloud (real workspace)
```sh
CLOUD_ENV=<env> go test ./acceptance -run TestInvariant -count=1
# or via deco:
deco env run -i -n aws-prod-ucws -- go test ./acceptance -run TestInvariant -count=1
```
When `CLOUD_ENV` is non-empty, `TestInvariant` uses `internal.PrepareServerAndClient` (real workspace config, `DATABRICKS_RATE_LIMIT=100`, no custom `RoundTripper`), skips `Cloud = false` suites (`migrate`, `auto-migrate`, `validate_bitmap`), excludes `CONFIG_Cloud=true` entries from `EnvMatrixExclude`, and tags `$UNIQUE_NAME` with `newBundleNamePrefix()` for CI sweep attribution.

## Unavoidable Externals Decisions

- **`continue_293` (`CLI_293` v0.293.0)**: Lazily downloads/reuses the v0.293.0 binary once (`sync.OnceValues`) and lazily starts one shared loopback `testserver.New(t)` (`CompactJSON = true`) for its seed deploy. Subsequent in-process CLI calls use `loopbackServer.RoundTripper()`.
- **`validate_bitmap` (Python `databricks.bundles._bitmap`)**: A single persistent `python3` worker (`bitmapPythonWorker`, `PYTHONPATH=../python`) imports `databricks.bundles._bitmap` once and decodes encoded bitmaps over a mutex-guarded JSON-lines pipe.
- **`job_pydabs_10_tasks`**: `python/pyproject.toml` declares zero external runtime dependencies, so `createEditableVenv` runs `uv venv --quiet` and writes `site-packages/databricks_bundles.pth` pointing to `../python` (avoiding `uv build` + `uv pip install` + 1500-file venv cleanup). `process.WithStub` routes `python -m databricks.bundles.build` to a warm 2-worker Python pool (`pydabsWorkerPool`, started concurrently) with `sync.OnceValues` cross-variant caching (`pyCache`, keyed on `(inputConfig, phase, canonicalized input)`). `TestInvariant` runs all subtests across a weight-ordered `GOMAXPROCS` (`-parallel`) worker pool so the `continue_293` and `pydabs` seeders start deterministically at `t=0` without runqueue-tail stalls.

## Measured Results (8-core Arclet, 2026-12-16, same CLI on both sides)

Measured before the bash suite was removed. Both suites ran this branch's CLI, which includes the CLI speedups from #8933 and #8936. Times are `go test` wall time with a warm build cache, runs interleaved.

| | Bash (`TestAccept/bundle/invariant`, removed) | New (`TestInvariant`) | Speedup |
|---|---|---|---|
| All 743 local variants | 107-109s | 18-23s | about 5-6x |
| Without `job_pydabs_1000_tasks` (736 variants) | 89-90s | 12.8-13.5s | about 7x |

`job_pydabs_1000_tasks` has since left the suites for `TestAccept/bundle/resources/jobs/big_job_1000_tasks`.

## Follow-ups

- In-process support for paths no invariant exercises: account commands, `--log-file stdout`, and file transfers to the fake storage host (`libs/filer.newTransferClient`). Each needs a test that uses it.
- CLI speedups, each as its own PR measured on the same CLI. Merged: cached struct metadata in `libs/dyn/convert` (#8933) and `libs/structs/structaccess` (#8936). Remaining candidates: skipping no-op mutator passes; building only the invoked `bundle` subcommand; initializing only the direct-engine adapters a plan needs; caching the embedded bitmap schema (`bitmap.parseSchema` is 5% of the profile).
- An app update interrupted after it started (at the start or a status poll) is never checked again: the next deploy records the new config with a state-only update, so a failed update goes unreported. The fake server's app updates always succeed, so `interrupted_update` can't catch it; it needs a test where the update fails.
