# Testing a new resource

Every item here ends with a command that proves the test exists and ran. A test that is written but
never selected is the most common gap in resource PRs, so run the proof commands, not just the
tests.

## 1. Go tests that must know about the type

Most of these are completeness tests that fail until you add the type. That is intended: the
failure tells you which decision you have not made yet.

| Test | What it enforces | Run alone |
|---|---|---|
| `TestAll` in `bundle/direct/dresources/all_test.go` | Create, read, supported update and delete through the adapter against the fake, comparing populated fields except those filtered by ignore rules. Populate every field in the input returned by `testDeps` when dependencies are needed, otherwise in `testConfig`; the callback replaces that entry. Require `--- PASS: TestAll/<plural>`; parent success does not prove registration. Ignored fields need resource-specific plan coverage. | `go test ./bundle/direct/dresources -run 'TestAll/^<plural>$' -v -count=1` |
| `TestCreateRecoveryCoverage` in `create_recovery_coverage_test.go` | A create recovers when a request fails before or after the backend creates the object, or has a documented reason in `createRecoveryOptOut`. Use `recoverCreate` or `retrySafe` when the API supports them. | `go test ./bundle/direct/dresources -run TestCreateRecoveryCoverage -v -count=1` |
| `TestNoUpdateResourcesCoverAllFields` in `bundle/direct/dresources/all_test.go` | Skips adapters with `DoUpdate` or an override; record those as inapplicable. Otherwise require its `<plural>` subtest PASS: every settable field must have a `recreate_on_changes`, `provided_id_fields`, `ignore_local_changes`, or output-only `ignore_remote_changes` rule. Input-only ignores and parent-id rules are not counted. | `go test ./bundle/direct/dresources -run 'TestNoUpdateResourcesCoverAllFields/^<plural>$' -v -count=1` |
| `TestNameStableOrOptedOut` in `bundle/direct/dresources/all_test.go` | A backend-assigned `name` on a type with `DoUpdate` is declared in `stable_output_fields`. | `go test ./bundle/direct/dresources -run TestNameStableOrOptedOut -v -count=1` |
| `TestPermissionIDFieldsStable` (same file) | A nonstandard permission ID field absent from authored input has stable output declared. | `go test ./bundle/direct/dresources -run TestPermissionIDFieldsStable -v -count=1` |
| `TestInputSubset`, `TestRemoteSuperset` in `type_test.go` | Config fields exist in the state type; state fields exist in the remote type. Exceptions are explicit lists in that file and must have a comment. | Type checks in the grouped commands below |
| `TestResourceConfig`, `TestGeneratedResourceConfig`, `TestConfigFiles`, `TestResourcesYML*` in `all_test.go` and `config_test.go` | Every rule in `configs/<plural>.yml` resolves to a real field, no rule duplicates the generated file, the file name is a registered type. | Rule checks below |
| `TestCustomMarshalerIsImplemented`, `TestResourcesAllResourcesCompleteness`, `TestSupportedResources` in `bundle/config/resources_test.go` | The config type has value-receiver `MarshalJSON` and pointer-receiver `UnmarshalJSON`; it is in `AllResources()` and `SupportedResources()`. | Config checks below |
| `TestBundleResourcePluralNamesResolveInWorkspaceURLs` (same file) | A supported type has a nonempty `ResourceURL` pattern or an explicit `noURL` entry. Separately verify route and identifier evidence using wiring section 5 and document the actual unsupported reason; this completeness test checks neither. | `go test ./bundle/config -run TestBundleResourcePluralNamesResolveInWorkspaceURLs -v -count=1` |
| `TestResourcesBindSupport` (same file) | `Exists` works for the type through a strict mock; add an instance to the fixture and a mock expectation for the GET call `Exists` makes. | `go test ./bundle/config -run TestResourcesBindSupport -v -count=1` |
| `TestAllResourcesMocked`, `TestAppropriateResourcesAreRenamed`, `TestProcessTargetMode*` in `bundle/config/mutator/resourcemutator/apply_target_mode_test.go` | The dev-mode fixture has an instance of the type; a user-facing `Name` gets the dev prefix unless the type is listed as not user-named with a reason. | Preset checks below |
| `TestRunAs*` in `run_as_test.go` | Add `<plural>` to the sorted expected list in `allResourceTypes`, which asserts the exact `Resources` keys. Independently, `TestRunAsSupportListsAreComplete` requires the type in exactly one of `allowList` in `run_as_test.go` or `runAsUnsupportedResources` in `run_as.go`; behavior cases exercise propagation or the "not supported" diagnostic. | `go test ./bundle/config/mutator/resourcemutator -run TestRunAs -v -count=1` |
| `TestAllResourcesExplicitlyDefinedForPermissionsSupport` in `apply_bundle_permissions_test.go` | The type is in the permissions level map or in the unsupported list. | `go test ./bundle/config/mutator/resourcemutator -run TestAllResourcesExplicitlyDefinedForPermissionsSupport -v -count=1` |
| `TestStateToBundle*` in `bundle/statemgmt/state_load_test.go` | State with the type loads back into config with id and modified status. `AssertFullResourceCoverage` checks that each user resource has a fixture. | `go test ./bundle/statemgmt -run TestStateToBundle -v -count=1` |
| `cmd/experimental/workspace_open_test.go` | If you added a URL pattern: the completion list, help text and unknown-type error list it. | URL checks below |
| `TestInvariantConfigsCoverage` in `acceptance/invariant_test.go` | Template content defines the resource and, when supported, attaches grants or permissions. File existence alone is insufficient. It does not check the matrix; see section 2. | `go test ./acceptance -run '^TestInvariantConfigsCoverage$' -v -count=1` |
| `TestInvariantConfigsListed` (same file) | Every template is registered in `EnvMatrix.INPUT_CONFIG` unless explicitly exempted in `UnlistedInvariantConfigs`. A new exemption is not a substitute for running the template. | `go test ./acceptance -run '^TestInvariantConfigsListed$' -v -count=1` |
| `test_python_support_coverage`, `test_has_all_test_cases`, `test_core_public_api` under `python/databricks_tests/core/` | PyDABs has a support fixture, a generated test case and an updated public API snapshot for the type (only when PyDABs generates it; see readiness check 2.10). | `cd python && uv run pytest databricks_tests/core -q` |

Use `-count=1` so Go does not report a cached result as a run. Require named test or resource-subtest
PASS lines. `--- PASS: TestAll` alone does not prove `TestAll/<plural>` ran, even without a
`[no tests to run]` warning. Require the no-update resource subtest only when it applies as described
above; do not count an absent inapplicable subtest as a failure.

Grouped proof commands use code blocks so the regexp alternation is copied literally. A
backslash before a pipe makes it match a literal pipe and selects none of these test names.

```bash
go test ./bundle/direct/dresources -run '^(TestInputSubset|TestRemoteSuperset)$' -v -count=1
go test ./bundle/direct/dresources -run '^(TestResourceConfig|TestGeneratedResourceConfig|TestConfigFiles|TestResourcesYML.*)$' -v -count=1
go test ./bundle/config -run '^(TestCustomMarshalerIsImplemented|TestResourcesAllResourcesCompleteness|TestSupportedResources)$' -v -count=1
go test ./bundle/config/mutator/resourcemutator -run '^(TestAllResourcesMocked|TestAppropriateResourcesAreRenamed|TestProcessTargetMode.*)$' -v -count=1
go test ./cmd/experimental -run 'TestBuildWorkspaceURL|TestWorkspaceOpenCommand' -v -count=1
```

## 2. The acceptance set

Directory layout under `acceptance/bundle/resources/<plural>/` plus three directories elsewhere.
Adapt the applicable exemplar's tests and add required coverage it lacks; older resources do not
all use this directory layout.

| Directory | Covers | Settings |
|---|---|---|
| `resources/<plural>/basic/` | `bundle summary` before and after deploy with id and URL, the create request body via `print_requests.py`, a redeploy that plans nothing, an in-place update when supported, a recreate-triggering change when one exists (plan it and deploy with `--auto-approve`), destroy with the delete request when supported. Document inapplicable operations. Uses `$UNIQUE_NAME` in every name, creates its own prerequisites, cleans up in a trap. | `Cloud = true`: the same directory runs locally and against a real workspace and must print the same output in both (`.agents/rules/testing.md`); `secrets/basic` is a precedent. `RecordRequests` is inherited from the parent `resources/test.toml`. This is the live run the resource README requires. Do not add a separate cloud-only `lifecycle` directory for the same behavior; some exemplars, such as `features`, predate that rule. |
| `resources/<plural>/remote-delete/` | Delete the object out of band with the CLI's own command, then `bundle plan` must detect it is gone and plan a create. | Local only. |
| `deployment/bind/<singular>/` | Create the object outside the bundle with the CLI's own create command, `bundle deployment bind` it, `bundle plan` (no recreate), `bundle deploy`, `unbind`, `bundle destroy`, then read the object with the CLI to show it still exists. Summaries alone miss a bind that stores the wrong id or state and an unbind that leaves the entry behind; `bind/volume` and `bind/schema` show the deploy, unbind, destroy and read steps but skip the plan, and some newer bind tests stop at summaries. | Inherits `Cloud = true` from `deployment/test.toml` unless a leaf opts out. Decide how DMS recording/history affects output: `bind/feature_spec/test.toml` uses an `OUTPUT_MODE` matrix, paired exclusions and `EnvVaryOutput`. Older bind tests stub GET with a `[[Server]]` block; use the stateful fake when it models the route. |
| `invariant/configs/<singular>.yml.tmpl` | The generic no-drift, delete-idempotent and destroy-idempotent suites run your config. Add `-init.sh` and `-cleanup.sh` next to it if the resource needs a parent object the harness does not provide. | Register under `EnvMatrix.INPUT_CONFIG` in `invariant/test.toml`. Add commented exclusions for unsupported DMS/cloud legs. Write-only inputs stripped from saved plans also need a `READPLAN=1` exclusion in `invariant/no_drift/test.toml`, following `secret.yml.tmpl`, until reload can recover them. Exclude new direct-only types from `migrate` and `auto-migrate`: those replay captured Terraform-state fixtures for a closed migration set, not an old-engine deploy. |
| `python/<plural>-support/` | The PyDABs model loads from YAML and from Python and a mutator runs. Six files; copy an applicable sibling directory. | `EnvMatrix.PYDAB_VERSION = ["current"]` for a brand-new type. Only for types PyDABs generates (no `launchStageOverrides` entry below public preview). |
| `refschema/output/<plural>.txt` | Generated listing of the type's fields and which are state. | Run `./task generate-refschema`; commit it. A resource-scoped acceptance `-update` does not regenerate this listing. |

Script conventions, all enforced by review: wrap every command in `trace`; one-line `title` per
phase; `musterr` for a command that must fail; `print_requests.py //<api-path>` instead of inline
`jq` on the request log; `replace_ids.py` right after the first deploy; project any API read you
print to the fields you assert; record whole plan entries with `plan_filter.py` unless the test
asserts on `remote_state` itself; commit static inputs instead of generating them in the script.

Choose updates that exercise the resource's main payload. Changing only a description does not
verify a nested definition's replacement, clearing, or drift repair. Where relevant, extend the
`basic` test with a content edit, removal of an optional nested value, and a clean subsequent plan;
use at least two elements when testing list ordering. Distinguish a server that reorders accepted
input from one that rejects noncanonical input, using API docs or cloud evidence before asserting
permanent drift. Test etag conflicts before planning, the warning/refusal/explicit-overwrite flow,
and saved-plan rejection as described in readiness check 2.11. Include a forced saved-plan apply:
it can acknowledge drift observed during planning, but must still reject a later edit. Development
presets need an acceptance case showing the resource's displayed name, not only a fixture entry.

Every `EnvMatrix` variant sharing an output file must produce the same content. For intentional
differences, set `EnvVaryOutput` to a matrix key and write them to files with `.<value>.` in the name,
as `bind/feature_spec` does with `out.bind.$OUTPUT_MODE.txt`. Variants of other keys still share
those files.

The bundle tree runs a `DMS=` and a `DMS=true` leg by default; a type absent from `dmsResourceTypes` in
`libs/testserver/bundledeployments.go` fails the second leg on the first deploy, so either add it
there (the list mirrors the service's allowlist; coordinate the backend change) or exclude the leg
with a comment that says why.

## 3. The fake server

Scope rule: model what the CLI's plan and apply depend on, and nothing else.

- Create returns the object with server-assigned fields filled (id, timestamps, derived names).
- Get omits fields verified not to be returned by the API, including those awaiting an
  `INPUT_ONLY` annotation. Document that evidence; apply readiness check 2.3's `RemoteType` check
  before retaining a temporary bridge.
  Generic CRUD equality filters ignored fields; add a resource-specific deploy-then-plan case
  for the intended no-drift behavior, and exercise a local field change where applicable.
- Update applies the mask the adapter sends with that API's verified replacement or merge
  semantics. Accepting `*` does not establish that omitted fields are cleared: `secret.go`
  force-sends an empty comment because the backend merges. Model absent versus explicit clearing
  values as the real request does, and preserve server-assigned fields.
- If the API supports etag preconditions, Update rejects a supplied stale token before changing
  state. Incrementing etags without checking them cannot verify concurrent-edit protection.
- Delete removes the object. A missing object returns 404 with a JSON body carrying `error_code`
  (`RESOURCE_DOES_NOT_EXIST`), a duplicate create 409 (`RESOURCE_ALREADY_EXISTS`), bad input 400
  (`INVALID_PARAMETER_VALUE`). Use the appropriate JSON `error_code` to preserve the API's
  specific error contract; arbitrary plain text can map to the wrong typed error.

Mechanics: find the applicable service file(s) under `libs/testserver/`; names vary (`feature.go`,
`feature_spec.go`, shared `postgres.go`). Add a map on `FakeWorkspace` keyed by id and routes in
`handlers.go` next to the neighboring service. A handler that accesses the map directly starts
with `defer s.LockUnlock()()`. `MapGet` and `MapDelete` acquire that lock themselves; do not call
either while holding it. For an asynchronous API, return a pending operation at least once before
completing, so the adapter's polling runs locally. The map helpers model successful get and delete
operations, but `MapGet` returns a missing-item body with only `message` and `MapDelete` returns
no body. Use resource-specific handlers for the required JSON `error_code` contract; do not copy
those missing-item responses. Input validation and error contracts needed by CLI tests belong in
the stateful handler, as `.agents/rules/testing.md` requires. Compare scope with an applicable
exemplar; extra code calls for inspection of unrelated service policy, not rejection by size.
Keep necessary CLI test contracts local, and verify additional field-combination, cascade, or
error-aggregation behavior against server source or a cloud test.

Do not encode failure triggers in fixture data. Transport and response faults come from
`acceptance/bin/fault.py` and `kill_after.py`, which the harness already provides.

## 4. Proving a test ran

```bash
set -o pipefail

# every subtest for the resource, with its matrix variants
go test ./acceptance -run 'TestAccept/bundle/resources/^<plural>$' -v -count=1 2>&1 | grep -E -- '--- (PASS|SKIP|FAIL): '

# the invariant suite actually selected your config
go test ./acceptance -run 'TestAccept/bundle/invariant/no_drift' -v -count=1 2>&1 | grep -F -- '--- PASS:' | grep -F 'INPUT_CONFIG=<singular>.yml.tmpl'

# supported DMS legs pass; counts passing subtests, not log lines
go test ./acceptance -run 'TestAccept/bundle/resources/^<plural>$' -v -count=1 2>&1 | grep -c -- '--- PASS.*DMS=true'

# materialized eligibility and matrix settings after inheritance (a subset; see below)
cat acceptance/bundle/resources/<plural>/*/out.test.toml
```

A successful proof requires a zero pipeline exit status and a PASS line for the full template
filename. RUN, SKIP and FAIL lines do not prove execution passed; matching only the singular can
select a sibling such as `secret_scope.yml.tmpl` for `secret`. `pipefail` also preserves a failing
`go test` exit status even if another selected subtest passed.

Keep the resource segment anchored: each slash-separated `-run` segment is an unanchored Go
regexp. `models` also selects `registered_models`; `^models$` selects only the intended resource.
A sibling's DMS passes cannot prove your resource's leg ran, and a broad `-update` rewrites its
goldens too.

For a deliberate DMS exclusion, retain the reason in the inherited `test.toml`'s
`EnvMatrixExclude` entry and record the actual selected variant results. The DMS count command
applies only to supported legs: require a positive count and a zero pipeline exit status.
Zero matches exits 1 and does not prove successful DMS execution.

`out.test.toml` is a selected view of effective settings. It includes eligibility and `EnvMatrix`,
but omits options such as `RecordRequests`; multi-condition matrix exclusions are also evaluated
at runtime. Read inherited `test.toml` files for those options and verify actual variant PASS or
SKIP lines rather than treating the materialized file as a complete execution record.

A test that does not appear in the first listing was not selected. Tests under `Cloud = true` also
run locally; the cloud run is additional. On the PR, the Integration Tests logs report
`Selected N changed tests (...)`, including a selection limit, followed by `PASS` and `SKIP`
lines. `CloudEnvs`, `CloudSlow` and other effective settings can skip a selected test. Confirm
your `basic` test is in the `PASS` lines at the reviewed head and intended environment;
a green check alone is insufficient. If the evidence is inaccessible, report cloud execution
as unverified and ask for the relevant log or a targeted run.

To force a named test past the PR's changed-test selection limit, follow
[`acceptance/README.md#running-named-tests-on-a-pr`](../../../../acceptance/README.md#running-named-tests-on-a-pr):
put an `aws:`, `azure:`, `gcp:` or `cloud:` line naming the full `TestAccept/...` test in the PR's
last commit message. Named tests still require `Cloud = true` and matching `CloudEnvs`; verify
their actual PASS lines. The merge queue ignores these commit-message selectors.

## 5. Regenerating goldens

```bash
go test ./acceptance -run 'TestAccept/bundle/resources/^<plural>$' -update -count=1
go test ./acceptance -run 'TestAccept/bundle/resources/^<plural>$' -count=1
```

Run without `-update` afterwards and require a clean pass. Before `-update`, variants sharing an
output file must agree; use `EnvVaryOutput` for intentional variant-specific output.
`./task test-update` regenerates the whole suite and can pick up unrelated drift; revert any output
file you did not mean to change.
Regenerate `out.test.toml` files alone with
`go test ./acceptance -run '^TestAccept$' -only-out-test-toml`.

## 6. The cloud run

A new type needs at least one test executed against a real workspace before the PR merges.
`Cloud = true` on the `basic` directory makes it eligible for the additional cloud run.
Verify selection and passing execution in the Integration Tests logs as described above, or
run it directly. Keep the evidence linked in the review; the description need not repeat it.
Use the named-test procedure in section 4 if PR selection does not include the intended test.

To run it before the PR opens, when you have access:

```bash
deco env run -i -n aws-prod-ucws -- go test ./acceptance -run 'TestAccept/bundle/resources/^<plural>$/^basic$' -v -count=1
```

If the test cannot run on one cloud, narrow it with `CloudEnvs` in its `test.toml` and say why in a
comment there.

## 7. Changelog fragment

One new file `.nextchanges/bundles/<plural>.md`, one line, imperative, ending with the PR link:

```
* Add the `<plural>` resource for <one phrase on what it manages>. ([#NNNN](https://github.com/databricks/cli/pull/NNNN))
```

Never edit `CHANGELOG.md` or `.nextchanges/version`.

## 8. Before opening the PR

Follow `.agents/skills/pr-checklist/SKILL.md`: `./task fmt`, `./task checks`, `./task lint`,
`./task test`, the generators you touched (`./task generate-schema`, `./task generate-direct`,
`./task pydabs-codegen pydabs-test pydabs-lint pydabs-docs` when Python changed), then the cleanup
scan for debug prints and stray files. Use the PR template's three sections and keep the
description short; the diff carries the detail.
