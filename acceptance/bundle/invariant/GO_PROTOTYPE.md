# In-Memory Go Invariant Tests (Prototype)

Re-implementation of `acceptance/bundle/invariant/{no_drift,migrate,auto-migrate,continue_293,delete_idempotent,destroy_idempotent,validate_bitmap}` as parallel, in-process Go tests in `acceptance/invariant_go_test.go` (`TestInvariant`, `TestInvariantVariantsMatchOldSuite`).

## Design

- **In-process CLI**: Every CLI invocation builds `cmd.New(ctx)` and calls `cli.Execute(ctx, args)` directly in memory with mutex-guarded `syncBuffer` streams for `stdin`, `stdout`, and `stderr`. No compiled `databricks` subprocess or `bash` driver is spawned for the CLI under test.
- **In-memory testserver (`http.RoundTripper`, zero sockets)**:
  - `testserver.NewInMemory(t)` creates a single shared `*testserver.Server` with `URL: "http://testserver.test"` and named hosts (`http://storage.testserver.test`) without binding TCP listeners.
  - `(*testserver.Server).RoundTripper()` dispatches HTTP requests directly to `withKillRules(..., router, ...)` via a lightweight `inMemResponseWriter` (with `sync.RWMutex` for token/host lookups), rejecting any external host.
  - Per-test `FakeWorkspace` isolation continues to work via unique `DATABRICKS_TOKEN` per variant.
- **Matrix & config parity**: `TestInvariant` uses `internal.LoadConfig`, `internal.ExpandEnvMatrix`, `getSkipReason`, `buildTestEnv`, and `checkEnvFilters` directly from `test.toml` files, preserving all `INPUT_CONFIG x DMS x READPLAN` variants (`743` local, `413` cloud), `EnvMatrixExclude` rules, `Cloud`/`CloudEnvs`/`CloudSlow` gating, and `ENVFILTER` support.
- **Go ports of acceptance helpers**:
  - `envsubstString` (exact `$VAR` / `${VAR}` substitution preserving `$$` / `$${...}` escapes)
  - `assertNoPanicOrInternalError` (`!panic:` / `!internal error`)
  - `verifyNoDriftJSON` / `verifyUpdateJSON` (plan JSON action checks)
  - `stripCanRemoveLines` (`# CAN_REMOVE` removal check in `no_drift`, preserving `# CANNOT_REMOVE`)
  - `replayTFState` (Go port of `replay_tfstate.py` using `json.Decoder` + `UseNumber()` to preserve >2^53 IDs)
  - Per-config init/cleanup hooks (`feature`, `feature_spec` + SQL statements, `materialization_set`, `synced_database_table`, `secret`, `vector_search_index`, `job_pydabs_*`)

## How to Run

### Local (in-memory fake server)
```sh
go test ./acceptance -run TestInvariant -count=1
go test ./acceptance -run TestInvariant -race -count=1
go test ./acceptance -run TestInvariantVariantsMatchOldSuite -count=1
```

### Cloud (real workspace)
```sh
CLOUD_ENV=<env> go test ./acceptance -run TestInvariant -count=1
# or via deco:
deco env run -i -n aws-prod-ucws -- go test ./acceptance -run TestInvariant -count=1
```
When `CLOUD_ENV` is non-empty, `TestInvariant` uses `internal.PrepareServerAndClient` (real workspace config, `DATABRICKS_RATE_LIMIT=100`, no custom `RoundTripper`), skips `Cloud = false` suites (`migrate`, `auto-migrate`, `validate_bitmap`), excludes `CONFIG_Cloud=true` entries from `EnvMatrixExclude`, and tags `$UNIQUE_NAME` with `newBundleNamePrefix()` for CI sweep attribution.

## Production-Code Changes and Why

### Concurrency & Context Isolation (`t.Parallel()` + `-race`)
1. **`libs/env/context.go` & `libs/env/loader.go`**:
   - Added `env.WithEnv(ctx, map)` (isolated per-context environment without falling back to `os.LookupEnv` / `os.Environ`), `env.Unset(ctx, key)`, `env.IsIsolated(ctx)`, and `env.HasOverrides(ctx)`.
   - Updated `env.NewConfigLoader(ctx)` to check `Lookup` and call `cfg.SetAttrSource`.
2. **`libs/httptransport/context.go`**:
   - Added `httptransport.WithTransport(ctx, rt)` and `httptransport.FromContext(ctx)`.
3. **`bundle/config/workspace.go` (`Workspace.Client`)**:
   - Honors `httptransport.FromContext(ctx)` before `cfg.EnsureResolved()` and preserves `cfg.HTTPTransport`. Uses `env.NewConfigLoader(ctx)` and isolated `ConfigFile` lookup when `env.IsIsolated(ctx)` or `env.HasOverrides(ctx)`.
4. **`cmd/root/auth.go` & `cmd/api/api.go`**:
   - `MustWorkspaceClient`, `MustAccountClient`, and `cmd/api` honor `httptransport.FromContext(ctx)` and `root.ApplyEnvLoaders(ctx, cfg)`.
5. **`libs/filer/files_client.go` (`newTransferClient`)**:
   - Reuses `httptransport.ConfiguredTransport(httptransport.Unwrap(cfg.HTTPTransport))` when set.
6. **`cmd/root/auth_options.go`, `cmd/root/root.go`, `cmd/root/logger.go`**:
   - Added `root.WithoutGlobalLogger(ctx)` to skip `slog.SetDefault` / `stdlog.SetOutput` and route default logs to `cmd.ErrOrStderr()` / `cmd.OutOrStdout()`.
7. **`libs/sdkgo/useragent_isolate.go`, `bundle/direct/{bundle_plan,bundle_apply}.go`, `cmd/bundle/utils/process.go`**:
   - Added `sdkgo.IsolateUserAgent(ctx)` (clips the SDK's `useragent` slice to `cap == len`) at `CalculatePlan`, `Apply`, `WithLineage`, and `checkAutoEnrollment` so concurrent `dagrun` / background goroutines cannot race on `useragent.InContext` spare slice capacity under `-race`.
8. **`libs/cmdio/lipgloss.go`**:
   - Added a `sync.Mutex` around `profileWriter.Write` writes so concurrent `dagrun` resource apply logs do not race on shared error buffers.
9. **`libs/testserver/server.go`**:
   - Added `testserver.NewInMemory(t)`, `(*Server).RoundTripper()`, `sync.RWMutex` for token/host lookups, and `CompactJSON` option.

### Performance Optimizations (Behavior-Preserving, Full Acceptance Verified)
- **`libs/structs/structaccess/get.go`**: Cached per-type struct field resolution (`structMetaCache`).
- **`libs/dyn/mapping.go`, `libs/dyn/merge/elements_by_key.go`, & `libs/dyn/convert/{struct_info,from_typed,to_typed,sdk_native_types}.go`**: Cached `structInfo` (`sync.Map`) with precomputed `orderedField`, `orderByKey`, and `hasDeepForceEmpty`; added lazy `Mapping.index` (linear scan for `<= 8` keys), `SetNewLoc`, non-boxing `fromTypedValue`/`toTypedValue`, `freshZero` tracking in `ToTyped` to skip redundant `SetZero`, and a sorted-unique fast path in `ElementsBySortedKey`.
- **`libs/dyn/visit.go`, `libs/dyn/walk_read_only.go`, & `libs/dyn/dynvar/resolve.go`**: Lazy `suggestKeys` computation only when `noSuchKeyError.Error()` is formatted; added `WalkReadOnlyScratch` (reusing the path slice backing array across recursion) for `dynvar`, `bundle/config/validate`, and `bundle_plan` reference extraction; and short-circuited `dynvar.Resolve` after a read-only scan when zero references exist.
- **`libs/dyn/jsonloader/json.go` & `bundle/config/mutator/python/python_mutator.go`**: Added `LoadJSONWithDiagnostics` (with duplicate-key warnings and int64-overflow fallback to `yamlloader`) so `loadOutput` parses Python JSON without `yaml.v4` overhead.
- **`libs/calladapt/{calladapt,validate}.go`, `bundle/direct/{pkg,bundle_plan,apply}.go`, `bundle/direct/dresources/{adapter,all,job}.go`, `bundle/phases/deploy.go`, & `bundle/configsync/permissions.go`**: Cached `PrepareCall`, `EnsureNoExtraMethods`, and `Adapter` validation in `sync.Map`; lazily initialized only the resource adapters actually needed (`dresources.InitOne`) instead of calling `InitAll` on every plan/deploy/destroy; skipped `InitForApply` JSON decoding for `Delete`/`Skip` plan entries; skipped `loadPersistedState` on `ResourceJob` delete/recreate (where `DoDelete` uses only the job ID); added `dresources.WithAllowSummaryDeleteRead` / `WithReadForDelete` so `bundle destroy` and non-plan `deploy` deletes check job existence via single-page `GetByJobId` instead of paginating all task pages; and replaced `GetResourceTypeFromKey(fullPath.String())` in `bundle_plan.go` with direct `config.GetNodeAndType`.
- **`bundle/bitmap/{schema,builder}.go`**: Cached `EmbeddedSchema()` (`sync.OnceValue`) and its `indexSchema` lookup map (`embeddedSchemaIndexOnce`).
- **`bundle/config/validate/{required,enum,sensitive_variable_references,tf_only_references}.go`**: Cached schema tries via `sync.OnceValues` and used `dyn.WalkReadOnlyScratch`.
- **`cmd/cmd.go`, `cmd/root/{command_spec,tree}.go`, & `cmd/bundle/bundle.go`**: Cached `topLevelSpecs`/`topLevelCommandGroups` via `sync.OnceValue`, deferred placeholder `*cobra.Command` construction until non-direct commands (`help`, `completion`, flags) need them, built only the invoked `bundle` subcommand when `root.SubArgs` names a direct subcommand, and replaced `reflect.DeepEqual` in `NewCommand` with direct field checks.
- **`libs/git/ignore.go`**: Cached compiled default `stringIgnoreRules` via `sync.Map`.
- **`bundle/mutator.go`, `bundle/config/root.go`, `bundle/config/mutator/...`, `bundle/libraries/...`, `bundle/phases/...`, `bundle/artifacts/prepare.go`, `bundle/scripts/scripts.go`, `cmd/bundle/utils/process.go`**:
  - Added `ApplyTypedSeqContext` and `MarkMutatorEntrySynced`; kept `ReadOnlyMutator` in scope in `ApplySeqContext`; combined `ApplyDefaults` rules into one `Mutate` pass; guarded unused resource-type-specific mutators/validators when their resource maps are empty and script hooks via `scripts.HasCommand`; used read-only `b.Config.Value()` checks (skipping no-op `Mutate` / `ToTyped` passes) in `SyncDefaultPath`, `ResolveVariableReferences`, `DropEmptyStrings`, `ComputeIdToClusterId`, `NormalizePaths`, `RewriteWorkspacePrefix`, `TranslatePaths`, `MergeJobTasks`, `collectLocalLibraries`, `ReplaceWithRemotePath`, `CheckForSameNameLibraries`, `ExpandGlobReferences`, and `LogDeployTelemetry`; and grouped typed-only mutators in `resourcemutator` with `ApplyTypedSeqContext`.
- **`libs/cache/cache.go`**: Fast-pathed `*noopFileCache` in `GetOrCompute`.
- **`libs/testserver/jobs.go`**: Unmarshaled `JobsCreate` directly into `jobs.JobSettings` instead of double-marshaling via `jsonConvert`.
- **`bundle/direct/dresources/job_run.go`**: Honored `retry.Interval(ctx, 0)` override for run polling (`DATABRICKS_BUNDLE_RETRY_INTERVAL_MS`).

## Unavoidable Externals Decisions

- **`continue_293` (`CLI_293` v0.293.0)**: Lazily downloads/reuses the v0.293.0 binary once (`sync.OnceValues`) and lazily starts one shared loopback `testserver.New(t)` (`CompactJSON = true`) for its seed deploy. Subsequent in-process CLI calls use `loopbackServer.RoundTripper()`.
- **`validate_bitmap` (Python `databricks.bundles._bitmap`)**: A single persistent `python3` worker (`bitmapPythonWorker`, `PYTHONPATH=../python`) imports `databricks.bundles._bitmap` once and decodes encoded bitmaps over a mutex-guarded JSON-lines pipe.
- **`job_pydabs_10_tasks` / `job_pydabs_1000_tasks`**: `python/pyproject.toml` declares zero external runtime dependencies, so `createEditableVenv` runs `uv venv --quiet` and writes `site-packages/databricks_bundles.pth` pointing to `../python` (avoiding `uv build` + `uv pip install` + 1500-file venv cleanup). `process.WithStub` routes `python -m databricks.bundles.build` to a warm 2-worker Python pool (`pydabsWorkerPool`, started concurrently) with `sync.OnceValues` cross-variant caching (`pyCache`, keyed on `(inputConfig, phase, canonicalized input)`). `TestInvariant` runs all 743 subtests across a weight-ordered `GOMAXPROCS` (`-parallel`) worker pool so 1000-task, `continue_293`, and `pydabs` seeders start deterministically at `t=0` without runqueue-tail stalls.

## Measured Results (8-core Linux, Go 1.27.5)

- **Old suite baseline (`TestAccept/bundle/invariant`)**: `157.374s` cold build+run; `98.555s` warm build on this machine (Coordinator reference warm baselines: `123.5s` / `117.6s`).
- **New (`TestInvariant` — 743 local variants)**: `4.862s`, `5.063s`, `4.943s`, `5.505s`, `5.709s` across 5 consecutive `-count=1` runs (**5-run median `5.063s`**: `19.5x` vs `98.555s` local warm, `31.1x` vs `157.374s` local cold, `23.2x` vs `117.6s` reference warm baseline, `24.4x` vs `123.5s`).
  - CPU profile (`inv_p2.cpu`, `22.57s` total Go samples):
    - `databricks-sdk-go/marshal.Unmarshal` (`reflect.(*visibleFieldsWalker).walk` `1.82s`, `reflect.StructTag.Lookup` `0.43s`): `3.97s` (17.6%)
    - `syscall.Syscall6` / `Syscall`: `3.10s` (13.7%)
    - `libs/dyn/convert` (`fromTypedStruct` `1.97s` + `toTypedStruct` `0.99s`): `2.96s` (13.1%)
    - `runtime.mallocgc`: `4.33s` (19.2%)
- **Race detector**: `go test ./acceptance -run '^TestInvariant' -race -count=1` passes (`26.716s`).
- **Full regression verification**:
  - `go test ./acceptance -count=1` passes (`456.005s`, all `2,119` `TestAccept` + `743` `TestInvariant` tests green).
  - `go test $(go list ./... | grep -v /acceptance)` passes.
  - `./task fmt-q` & `./task lint-q`: 0 issues.
- **Fidelity**:
  - `TestInvariantVariantsMatchOldSuite` confirms exact `743` local variants (`auto-migrate`: 42, `continue_293`: 51, `delete_idempotent`: 138, `destroy_idempotent`: 137, `migrate`: 42, `no_drift`: 264, `validate_bitmap`: 69) and `413` cloud variants.
  - Three injected bugs tested against both `TestAccept/bundle/invariant/...` and `TestInvariant/...` (and reverted):
    1. Dropping `settings.Name` in `ResourceJob` `makeJobRemote` -> caught as `update` drift by both (`no_drift`).
    2. Disabling `apierr.IsMissing` tolerance on delete in `bundle_plan.go` + `apply.go` -> caught as 404 delete failure on second deploy by both (`delete_idempotent`).
    3. Flipping bit 0 in `bitmap.Decode` -> caught as decoded `+P   variables` mismatch by both (`validate_bitmap`).
