# Wiring checklist

Every place a new resource type is registered, generated or tested. For each row: what to add, and
what catches it when forgotten. Rows marked **nothing catches it** are the ones to verify by hand
with the command given; they are where resource PRs most often come back from review.

Use `<singular>` and `<plural>` for the resource names, `<Type>` for the Go identifier.

## 1. Config type and registration (`bundle/config`)

| Add | Where | Caught by |
|---|---|---|
| `type <Type> struct { BaseResource; ID string \`json:"id,omitempty" bundle:"readonly"\`; <sdk>.<Resource> }` with value-receiver `MarshalJSON` and pointer-receiver `UnmarshalJSON` via the SDK `marshal` package | `bundle/config/resources/<singular>.go` (new) | `TestCustomMarshalerIsImplemented` in `bundle/config/resources_test.go` |
| `Exists(ctx, client, id)` using the service's Get and `apierr.IsMissing` | same file | `TestResourcesBindSupport`: add an instance to its fixture and a mock expectation for the Get call. The test binds with the id `"0"`; a composed id needs an entry in its per-type id map |
| `ResourceDescription()` with singular, plural and titles | same file | Empty plural panics at startup in `collectResourceMap` |
| `GetName()`, `InitializeURL(baseURL)`, `GetURL()` | same file | `TestBundleResourcePluralNamesResolveInWorkspaceURLs` requires a nonempty pattern or an explicit `noURL` entry. Verify route/identifier support separately (section 5), and document the actual reason for an unsupported URL |
| Map field `<Plural> map[string]*resources.<Type> \`json:"<plural>,omitempty"\`` | `bundle/config/resources.go`, the `Resources` struct | Everything below keys off it |
| Entry in `AllResources()` | `bundle/config/resources.go` | `TestResourcesAllResourcesCompleteness` |
| Entry in `SupportedResources()` | `bundle/config/resources.go` | `TestSupportedResources` |
| `Grants` or `Permissions` field on the type only if the API exposes a public grants or permissions surface for it | `bundle/config/resources/<singular>.go` | Derives `<plural>.grants` or `<plural>.permissions` keys; wire them through the adapter and coverage rows below |

## 2. Direct engine adapter (`bundle/direct/dresources`)

| Add | Where | Caught by |
|---|---|---|
| `Resource<Type>` with `New`, `PrepareState`, `DoRead`, `DoCreate`, `DoUpdate` (only if the API can update), `DoDelete` (omit only when deleting has no backend effect), and wait hooks for asynchronous APIs. Helper methods unexported; one SDK call on the normal write path; SDK errors without added resource context | `bundle/direct/dresources/<singular>.go` (new) | `NewAdapter` rejects wrong signatures and extra exported methods; `TestAll` runs CRUD against the fake |
| Create recovery: `retrySafe(err)` for an idempotent create, `recoverCreate` for a unique client-chosen name with a create-time lookup, `recoverStampedCreate` when the create request marks the object as this deploy's (see the README), or a reasoned `createRecoveryOptOut` entry if none fits. Recovery reads/retries are allowed | Adapter and `create_recovery_coverage_test.go`; copy the matching recovery pattern from `feature.go` or another applicable sibling | `TestCreateRecoveryCoverage` exercises failures before and after the backend creates the object |
| Entry `"<plural>": (*Resource<Type>)(nil)` | `bundle/direct/dresources/all.go` | Config-file tests can catch an omission when a config file exists; otherwise it can survive until plan time. Run `go test ./bundle/direct/dresources -run 'TestAll/^<plural>$' -v -count=1` and require `--- PASS: TestAll/<plural>`, not just its parent PASS |
| Derived `"<plural>.grants"` or `"<plural>.permissions"` registration when the config exposes that surface | `all.go`, using `ResourceGrants` or `ResourcePermissions`; `grantResourceToSecurableType` in `grants.go` or `permissionResourceToObjectType` in `permissions.go` | Exercise the derived resource with `TestAll` and acceptance coverage; `Configure` needs the service mapping |
| Permission identity mapping for a nonstandard ID field, with stable output declared when config does not set it | `permissionIDFields` in `permissions.go` and the parent resource YAML | `TestPermissionIDFieldsStable` |
| Populate every field in `testConfig["<plural>"]`, or in the input returned by `testDeps` when a parent object must exist first | `bundle/direct/dresources/all_test.go` | `prepareTestState` uses the callback return instead of `testConfig` when `testDeps` exists. Inspect that actual fixture; a CRUD pass with unset fields does not establish their round-trip behavior |
| `configs/<plural>.yml` with rules the proto cannot express: `provided_id_fields` for recreate-on-edit identity, `parent_id_fields` for a UC parent's identity that follows its rename, `stable_output_fields` for stable server output, `backend_defaults`, and commented annotation bridges | `bundle/direct/dresources/configs/<plural>.yml` (omit if empty) | `TestConfigFiles`, `TestResourceConfig`, `TestResourcesYMLNoRedundantRules`, `TestNameStableOrOptedOut`, `TestNoUpdateResourcesCoverAllFields` |
| `IDFromState` and `DoUpdateWithID` when the backend moves a child with its renamed parent; separate parent fields from fields whose own edits recreate or rename the object. Without an override, `NewAdapter` also requires genuine `updatable_id_fields`; parent fields alone fail validation. Resolve unsupported combinations separately, never with a dummy rule or unrelated override | Adapter and `parent_id_fields` in its YAML; readiness check 2.1 explains why secret's independent value override is not a general recipe | `TestAll` checks construction; add acceptance coverage for a parent rename, an explicit move to another parent, and subsequent clean plans |
| `sensitive_fields` for secret values and readable effective-value fields; `INPUT_ONLY` alone does not redact them | Resource YAML, following `configs/secrets.yml`; commented `READPLAN=1` invariant exclusion while saved-plan reload cannot recover stripped inputs | Inspect displayed/saved plans and persisted state, and verify ordinary deploy still creates the value |
| `KeyedSlices()` for unordered message lists, keyed by one real string field and its actual value; normalize unordered scalar input/read lists only when they cannot contain unresolved references | adapter file | **Nothing catches a wrong key**; preserve reference-bearing indices through input/state preparation, and apply readiness check 2.2 when GET reorders them |
| `apitypes.yml` pin only when the `apitypes.generated.yml` selection for the plural is wrong (for example a request type instead of the resource type) or missing | `bundle/direct/dresources/apitypes.yml` | **Nothing catches a wrong or misspelled pin**; a typo yields an empty generated config. Verify `configs/<plural>.generated.yml` lists the behaviors you expect |

## 3. Generated files

Planning rules and the user-facing schema are separate. `configs/<plural>.yml` controls plan
classification; `ignore_remote_changes` does not hide a field from JSON schema or Python models.
Before adding a resource-specific schema transform, check `annotation.Descriptor.OutputOnly`:
`annotations.yml` accepts `x-databricks-field-behaviors_output_only: true` under a field. The existing
`addAnnotations` and `removeOutputOnlyFields` passes then hide it from authored input without changing
the SDK or proto. An `IDENTIFIER` field can legitimately remain in the API even when the bundle
exposes a separate create-time ID. Do not assume a `bundle:"readonly"` shadow hides an embedded SDK
field: `fromTypeStruct` skips tagged fields before deduplicating property names, so check the output.

Run in this order after the Go types compile; `./task generate` runs all of them.

| Command | Writes | Check |
|---|---|---|
| `./task generate-refschema` | `acceptance/bundle/refschema/output/<plural>.txt` | File exists and lists the resource's fields with `STATE` or `ALL` |
| `./task generate-bitmap-schema` | `bundle/bitmap/schema.deflate`, `python/databricks/bundles/_bitmap/schema.deflate`, `acceptance/bundle/bitmap/full/output/<plural>.txt`, and the presence golden `acceptance/bundle/bitmap/presence/out.bitmap.b64` | Inspect the readable full listing for the new resource and commit all changed bitmap artifacts |
| `./task generate-schema` | `bundle/schema/jsonschema.json`, and rewrites `bundle/internal/schema/annotations.yml` adding `PLACEHOLDER` entries | Fill every placeholder for the type (resource-level description, `lifecycle`, each field without an upstream description), then run again. `TestRequiredAnnotationsForNewFields` detects annotation regeneration drift; manually check new-resource text because unchanged committed placeholders can pass |
| `./task generate-validation` | `bundle/internal/validation/generated/required_fields.go`, `enum_fields.go` | Entries for the type appear |
| `./task generate-direct` | `bundle/direct/dresources/apitypes.generated.yml`, `configs/<plural>.generated.yml` | The plural has an entry naming the resource type; the generated rules match the proto's `IMMUTABLE`, `OUTPUT_ONLY`, `INPUT_ONLY`. A missing entry means the heuristic found nothing: pin it |
| `./task pydabs-codegen` | `python/databricks/bundles/<plural>/`, `core/_generated/`, docs, test cases | Produced for every resource except those with a `PRIVATE_PREVIEW` or `PUBLIC_BETA` entry in `launchStageOverrides` (`bundle/internal/annotation/preview.go`). Regenerate the public API snapshot: `cd python && UPDATE_SNAPSHOTS=1 uv run pytest databricks_tests/core/test_public_api.py`. Preserve existing work and sync the `python/` and `python/codegen/` environments before running: the task deletes generated packages before invoking uv. After failure, inspect the affected paths, sync dependencies and rerun; if restoration is needed, restore only known disposable generated files from a saved pre-run state, preserving hand edits and other outputs such as the bitmap |
| `./task generate-check` | Reruns the reproducible generators and rewrites their outputs | After recording the intended generated changes, require `git diff --exit-code` and inspect `git status --short` for unexpected new files; CI checks the diff after this task |

Never edit `jsonschema.json`, `*.generated.yml`, the validation files or the Python packages by
hand. `annotations.yml` is the one hybrid file: generated structure, hand-written text.

## 4. Fake server (`libs/testserver`)

| Add | Where | Caught by |
|---|---|---|
| `<Plural> map[string]<sdk>.<Resource>` on `FakeWorkspace`, initialized in `NewFakeWorkspace` | `libs/testserver/fake_workspace.go` | `TestAll` 404s |
| Create, get, update, delete handlers with the JSON error shape in the testing reference. `MapGet`/`MapDelete` model successful map operations, but their missing-item responses lack `error_code`; use resource-specific handlers for that error contract. A dedicated method also handles assigned fields or masks | Applicable service file(s) in `libs/testserver/`, such as `feature.go` or the shared `postgres.go`; routes in `handlers.go` next to the neighboring service | `TestAll` and every acceptance test |
| The plural in `dmsResourceTypes`, mirroring the deployment-history service's allowlist (a backend change you coordinate), or an `EnvMatrixExclude` for `DMS=true` with a comment in the resource's `test.toml` and in `acceptance/bundle/invariant/test.toml` | `libs/testserver/bundledeployments.go` | **Nothing catches it in Go**; the `DMS=true` acceptance leg fails on the first deploy |

## 5. Bundle-wide behavior (`bundle/config/mutator/resourcemutator`, `bundle/phases`, `libs/workspaceurls`)

Each row is a decision, not a default. The code records it: the entry in the test's list, the
approval table, the exclusion line, with a one-line comment when the reason is not obvious.

| Decision | Where | Caught by |
|---|---|---|
| `run_as`: does deploying as another principal make sense? Put the type in exactly one supported/unsupported list and add `<plural>` to the sorted expected list in `allResourceTypes` | `allResourceTypes`, `allowList` and behavior fixtures in `run_as_test.go`; `runAsUnsupportedResources` in `run_as.go` | `allResourceTypes` asserts the exact `Resources` keys in its callers; `TestRunAsSupportListsAreComplete` independently enforces the two classification lists; other `TestRunAs*` cases exercise propagation or rejection |
| Development-mode presets: name prefix, tags, paused schedules. Check the API's name length and character constraints against the `[dev user]` prefix before deciding to prefix | `apply_presets.go`; fixture and carve-out list in `apply_target_mode_test.go` | `TestAllResourcesMocked`, `TestAppropriateResourcesAreRenamed` (a user-facing `Name` must be prefixed or carved out with a reason); the preset itself needs an acceptance test, nothing enforces that |
| Permissions: level map entry if the API has permissions, else the unsupported list | `apply_bundle_permissions.go`, `apply_bundle_permissions_test.go` | `TestAllResourcesExplicitlyDefinedForPermissionsSupport` |
| Grants: include the type when it exposes `Grants`, so repeated entries for a principal merge | `grantResourceTypes` in `merge_grants.go` | Exercise repeated principals and privileges in grants acceptance coverage |
| UC dependencies: if config names a catalog or schema by name that may be a bundle resource, rewrite it to `${resources.schemas...}`. If the API takes UUIDs instead of names, there is nothing to capture; document that users reference `${resources.schemas.<key>.schema_id}` explicitly | `capture_uc_dependencies.go` | **Nothing catches it**; add a case to the implicit-deps acceptance test |
| Approval prompt for deletion or recreation that loses data, is expensive to rebuild, drops child objects, or loses an identity the API minted | `approvalTable` in `bundle/phases/approval.go`, message in `messages.go`. Set deploy and destroy messages, or document why destroy is covered elsewhere or harmless | `TestApprovalTableEntries` checks listed entries and documented exceptions; reviewers decide whether a new type needs an entry, and the resource's `basic` golden checks its prompts |
| Workspace URL: verify the route, identifier kind and complete value path before adding a pattern; see below | `libs/workspaceurls/urls.go`; `cmd/experimental/workspace_open_test.go` lists; `acceptance/experimental/open/output.txt` | `TestBundleResourcePluralNamesResolveInWorkspaceURLs`; the `workspace_open_test.go` lists are exact and fail until updated, but do not prove the route or identifier is correct |
| State fixtures | `bundle/statemgmt/state_load_test.go`: one entry per `TestStateToBundle*` fixture | The tests assert full resource coverage and fail for a type without a fixture |
| Etag protection when edits since the last deployment must be preserved | Persist successful create/update tokens; check `dstate.ExportStateFromData`, `statemgmt/state_load.go`, bind, and `CheckDashboardsModifiedRemotely` in the plan/deploy prechecks. Readiness check 2.11 describes the dashboard precedent | **Nothing catches missing warning or force handling**; an external-edit acceptance case must warn on plan, refuse ordinary deploy, and allow explicit overwrite |
| `bundle run`: only if the resource has a run action | `bundle/run/runner.go` | Not applicable to most types |

Automatic through `BaseResource`: `lifecycle.prevent_destroy`, `lifecycle.depends_on`, telemetry,
`bundle summary`, `bundle open` (refuses when `GetURL` returns false), bind and unbind through
`Exists`.

### Workspace URL identity

Use first-party UI source or observed UI/API evidence for the route and every path segment's
identifier kind. Preserve the API name as deployment identity when the UI requires a different
UID. Postgres project/branch UIDs and their hierarchical API names are one such distinction;
do not substitute the API name into a UID-only route or change the state ID just to build a link.
Confirm the actual surface: a snapshot schedule, an individual snapshot and the bundle's internal
workspace-folder snapshot are different objects.

Trace required values through `dstate.ExportStateFromData`, `statemgmt.Load`,
`ResolveResourceReferencesForDisplay` and `InitializeURLs`. A UID on an SDK response alone
does not prove it reaches summary. Inspect `ResourceURL` and `BuildResourceURL` and their callers:
bundle summary/open and `experimental open` have different entry points. A static pattern or a
proposed lookup helper is not an implemented identity-resolution path. If that path is missing,
record the needed design and the actual unsupported-URL reason until it is implemented; do not
advertise the type in help/completion or fabricate a fallback route.

For URL support that needs lookups, resolve ancestors from the deployed resource identity, including
parents outside the bundle, and reuse shared-ancestor reads within the command. Validate observable
summary/open output and `experimental open --url` with UIDs deliberately different from API names.
Cover predeployment without resource lookups, bind/older state, external parents, empty/missing UIDs,
failed reads and shared-parent request counts. Specify supported-but-unavailable versus unsupported
behavior, preserve workspace selectors and escaping, and keep existing UC explorer links intact.
Pattern-only unit tests do not validate a real route; retain first-party route evidence and actual
current-head CI/cloud/API results with their coverage limits.

## 6. Tests and fixtures

See `testing.md` for the content of each. Registration points only:

| Add | Where | Caught by |
|---|---|---|
| `acceptance/bundle/resources/<plural>/{basic,remote-delete}/`, with `Cloud = true` on `basic` | new directories | Documented requirement, **not enforced**; reviewers check |
| `acceptance/bundle/deployment/bind/<singular>/` | new directory | same |
| Grants or permissions acceptance coverage when supported | `acceptance/bundle/resources/grants/<plural>/` or `resources/permissions/<plural>/`, plus an invariant template attaching that surface | `TestInvariantConfigsCoverage` requires config content for derived grants/permissions keys; exercise deploy, update and removal |
| `acceptance/bundle/invariant/configs/<singular>.yml.tmpl` (+ `-init.sh`, `-cleanup.sh` if needed) | new files | `TestInvariantConfigsCoverage` scans content for a definition of the type and, when supported, grants/permissions; an empty or unrelated file is insufficient |
| The file name under `EnvMatrix.INPUT_CONFIG`, plus `EnvMatrixExclude` for `DMS=true` or cloud when needed, and migration exclusions; exclude `invariant/continue_293` if its old CLI does not know the type | `acceptance/bundle/invariant/test.toml` and the subdirectories | `TestInvariantConfigsListed` checks matrix registration except templates in `UnlistedInvariantConfigs`; do not add a new exemption to hide a missing matrix entry. Use the execution proof in `testing.md` section 4 |
| `acceptance/bundle/python/<plural>-support/` when PyDABs generates the type | new directory, six files | `test_python_support_coverage` |
| `.nextchanges/bundles/<plural>.md` | new file | `task check-changelog` once the PR exists; reviewers otherwise. The line ends with the PR link, so fill the number in right after opening the PR |

## 7. Reading the generated rules back

After `./task generate-direct`, open `configs/<plural>.generated.yml` and compare with the API docs:

- Every `INPUT_ONLY` field should be under `ignore_remote_changes` with `spec:input_only`.
  For a setting awaiting that annotation, add a commented bridge only if the field exists in
  `RemoteType` but GET omits it. If it is absent from `RemoteType`, the planner suppresses remote
  differences when old equals new; `TestResourcesYMLNoRedundantMissingInRemote` rejects redundant
  manual ignores. Values echoed under another path must be exposed by `DoRead` in `RemoteType`.
  Remove bridges once generated rules cover them, and test the omission and local changes through
  resource-specific plans.
- Every server-computed field should be there with `spec:output_only`.
- Every create-only field should be under `recreate_on_changes` with `spec:immutable`.

Anything missing from that list and present in your hand-written `configs/<plural>.yml` is an
annotation the proto lacks. File it upstream and keep the hand rule commented as a bridge.

If the generated file is absent or says there are no field behaviors for the resource, the
generator did not find a matching API type: either the config type is a hand-written mirror (embed
the SDK type instead) or the heuristic picked nothing (pin the type in `apitypes.yml`). Do not
predict generated rules in a plan; read them back after `./task generate-direct`.
