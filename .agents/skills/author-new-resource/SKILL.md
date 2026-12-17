---
name: author-new-resource
description: Add a new resource type to Declarative Automation Bundles (the resources map in databricks.yml) on the direct deployment engine, for engineers who own an API but do not know the CLI codebase. Starts with an API readiness gate that sends API-shape problems back to the proto, then walks the wiring, generators, tests and PR in fixed phases with a verification command at each step. Use when asked to add, onboard or support a new bundle resource, or when an API team asks what DABs needs from their API.
---

# Author a new bundle resource

One resource per PR, with a thin SDK adapter and the canonical acceptance set below. Compare the
implementation with an applicable existing resource. Extra code calls for inspection of the API
shape and scope; line counts alone do not show that a design is wrong.

Work in phases. Each phase ends with a check. Do not start the next phase until the check passes.

References in this directory: `references/api-readiness.md` (phase 0), `references/wiring.md`
(phases 2 and 5), `references/testing.md` (phase 4), `references/pitfalls.md` (read once before
phase 2, and again before phase 6). Repo rules under `.agents/rules/` and
`bundle/direct/dresources/README.md` apply as well; where this skill and the README disagree, the
README is the contract and this skill is the path through it.

## Phase 0: API readiness gate

Before writing code, run every check in `references/api-readiness.md` against your proto (or the
pinned `.codegen/cli.json` if you have no universe checkout). Write the verdict table into your
notes: one line per check, STOP, ASK or NOTE, with the field or RPC concerned.

- Any STOP: draft the note from the reference for your API owners and stop here. Send it only
  through a workflow the user has authorized. Do not build a composite key, a plan override,
  or an engine change to compensate. Those will be rejected in
  review and cost more than the proto change.
- Any ASK: record the upstream request before the PR, file it when authorized, and carry the
  smallest commented bridge the reference allows.
- All NOTE: continue.

Check: the verdict table exists and has no STOP.

## Phase 1: establish the contract

Decide and write down in your working notes (the code records each of these from phase 2 on; the PR
description does not repeat them):

1. **Names.** Bundle plural and singular (`resources.<plural>`, snake_case, matching the API's
   collection name), Go type, SDK service and types: the resource message, the create request, the
   get response. Resolve the SDK selected by this checkout with
   `go list -m -f '{{.Dir}}' github.com/databricks/databricks-sdk-go`, then inspect
   `service/<pkg>/model.go` under that directory for the types. A match in another cached SDK
   version is not proof of availability; resolve a missing selected module before proceeding.
   If the SDK lacks the API, that is a separate SDK bump PR first; see `.agents/skills/bump-sdk`.
   Embed the message GET returns in the config type, so state and remote share one type and
   `RemapState` is not needed; server-only fields on it are covered by the generated output-only
   rules. When the create request nests the resource under a body field and takes `parent` and
   `<resource>_id` as path or query parameters (`json:"-"`, the AIP-133 shape), do not embed the
   request: wrap those identity fields around the embedded resource or its spec, as
   `bundle/config/resources/postgres_database.go` does (readiness check 2.1). Two exceptions
   apply to a flat create request: it carries inputs the resource message lacks, or the resource
   message marks a server-assigned field `REQUIRED` (it would become a required config key). In both cases
   embed the create request, pin the resource type in `apitypes.yml` so the generated rules still
   describe the read shape, and for the second case ASK for `OUTPUT_ONLY` upstream.
2. **Identity.** Which field or fields the engine stores as the id, how `DoRead` gets from id to a
   Get request, and whether changing a client-settable identity field recreates
   (`provided_id_fields`) or renames (`updatable_id_fields`). A backend-only id returned by Create
   needs neither rule; return it and let the framework persist it separately from state fields.
   If the API moves a child when its catalog or schema is renamed,
   following that rename requires `parent_id_fields`, `IDFromState`, and `DoUpdateWithID`.
   First check the constructor constraint in readiness check 2.1: parent fields alone do not
   permit `DoUpdateWithID`. Do not invent an updatable field or an override to bypass it.
   Resolve an unsupported combination separately, then test the parent rename and an explicit move.
3. **Mutability.** Which fields update in place, which are immutable (should already be annotated
   after phase 0), whether the update mask is `*` or a documented list, whether there is an update
   at all.
4. **Asynchrony.** Does create, update or delete return an operation; is the id available before
   completion; is the resource readable right after create.
5. **URL.** Does the workspace UI have a page for one instance; what first-party source verifies
   its route and each path segment's identity. A UI UID can differ from the API name stored as
   deployment identity. Follow the workspace URL identity checks in `references/wiring.md` section 5.
6. **Launch stage.** Field stages come from the proto. The resource's own stage is a CLI decision
   in `launchStageOverrides` (`bundle/internal/annotation/preview.go`) and decides PyDABs
   eligibility: no entry means a public Python package (readiness check 2.10).
7. **Exemplar.** Pick the existing resource closest to your shape and reuse its applicable parts,
   checking them against the contract and caveats below. Current precedents on `main` by shape:
   - server-assigned id and early create response: adapter `bundle/direct/dresources/instance_pool.go`,
     config `bundle/config/resources/instance_pools.go`, fake `libs/testserver/instance_pools.go`;
   - user-chosen full-name identity and a static partial update mask: `feature.go`;
   - redacted secret input with a readable effective value: `secret.go` with `configs/secrets.yml`,
     following the [comparison exception](../../../bundle/direct/dresources/README.md#overridechangedesc);
   - parent plus leaf AIP name: `mcp_service.go` with `configs/mcp_services.yml`;
   - composed id from two user fields, no UI page: `data_quality_monitor.go` with
     `configs/data_quality_monitors.yml`;
   - asynchronous create with the id available at once: `database_instance.go` (returns the id
     from the create response and polls in `WaitAfterCreate`).
   If one of these does not exist at your base commit, choose another applicable resource that
   follows the phase 2 contract: wait hooks when possible, a static or `*` mask, and a focused fake.
   Prefer YAML classification; follow the
   [OverrideChangeDesc contract](../../../bundle/direct/dresources/README.md#overridechangedesc)
   when YAML cannot express the needed logic.
   Never copy an adapter because it is recent; copy it because its shape fits.
   These are precedents for the named parts, not exceptions to the contract. The instance-pool
   config embeds a create request rather than the GET message and uses `RemapState`; choose the
   SDK embedding or documented exception in item 1 for your API. Its `Exists` returns missing-resource
   errors unchanged; use `apierr.IsMissing`. Its fake has bodyless and plain-text errors; follow the
   JSON error contract in the testing reference instead. MCP services have a longer adapter and
   a flat mirror config; their fake also has plain-text errors and helper missing-item responses
   that do not meet the JSON error contract. Reuse their identity and recovery pattern, but prefer
   the SDK embedding described in item 1 for a new type. Its `mcp_service.yml.tmpl` is in
   `UnlistedInvariantConfigs` and never runs; use registered templates such as `feature`,
   `instance_pool`, or `data_quality_monitor` for invariant patterns, and register your own.
   Preserve the existing `MaterializedFeatureMemberKey`, cluster `libraryKey` and removal-only
   `materialization_set` exceptions documented in the engine contract's
   [keyed-slice](../../../bundle/direct/dresources/README.md#slice-ordering-keyedslices) and
   [partial-update](../../../bundle/direct/dresources/README.md#no-update-or-a-partial-update)
   sections. For a new resource, follow readiness checks 2.2 and 2.6.
   Counts identify complexity to inspect, not a reason to reject a correct implementation.
   Copy the exemplar's applicable parts, including test scripts and fake behavior. Its test layout
   may predate the canonical set: instance pools use a flat directory, database instances have
   `recreate` and `single-instance`, and feature specs split plan cases across several directories.
   Add any required coverage the exemplar lacks. Search for existing helpers before copying a
   mechanism (`acceptance/bin/`, `acceptance/script.prepare`, `libs/` and neighboring mutators).
   For example, `resolveThreePartName` handles UC names and `feature_spec_setup` prepares a feature
   spec. Reuse an applicable helper; a small related helper can belong with the new resource when
   it closes a concrete duplication or consistency problem. Keep unrelated refactors separate.
   When printing an API GET response, the per-resource
   `<resource>_fields()` projection helper in the directory's `script.prepare` is required by
   `.agents/rules/testing.md`; add it when no suitable helper exists.

Check: the seven items are written down and the exemplar's files are open side by side.

## Phase 2: wire the resource

Follow `references/wiring.md` sections 1 and 2 in order: config type, registrations, adapter,
`all.go`, `all_test.go` fixture, `configs/<plural>.yml` with only the rules the proto cannot express
(each with a one-line comment naming the API behavior), fake server from section 4.

Rules that review enforces on the adapter:

- One SDK call on the normal create/update/delete path; return SDK errors without adding resource
  context, which the engine supplies. Failed creates use the README's recovery contract:
  `retrySafe(err)` for an idempotent create, `recoverCreate` for a unique client-chosen name with
  a create-time lookup, `recoverStampedCreate` when the create request marks the object as this
  deploy's (as jobs and pipelines do), or a justified `createRecoveryOptOut` entry when none fits.
  Recovery can perform extra reads and retries; do not replace it with an unconditional retry.
- Asynchronous waits go in `WaitAfterCreate`, `WaitAfterUpdate`, `WaitAfterDelete`, so state is
  persisted before polling. When create-wait work changes what persisted state should claim,
  implement `StateBeforeWait` as the README's async section describes.
- `RemapState` is a field copy; any remapping lives in `DoRead`.
- No nil checks on arguments the framework guarantees. `DoCreate` and `DoUpdateWithID` return a
  nonempty id from the response or operation metadata, or the stable client-chosen identity when
  the API returns no body (secret scopes). The framework rejects an empty id before saving state;
  add an adapter check only if a more specific error would add useful context.
- Prefer YAML classification. Use `OverrideChangeDesc` as a last resort when YAML cannot express
  the needed logic, following the [engine contract](../../../bundle/direct/dresources/README.md#overridechangedesc).
  Its comment explains why and names any replaced rule. If the need comes from an API shape or
  annotation gap, go back to phase 0 before writing the override.
- For a new resource, send `*` when supported, otherwise a documented static list accepted with
  the actual request body. If neither works, return to readiness check 2.6 before adding `DoUpdate`.
  Verify whether omitted fields are replaced or merged and how to clear them.
- Write-only secrets need `sensitive_fields` in the resource YAML as well as `INPUT_ONLY`.
  The annotation controls diffing, not plan/state redaction. Follow `configs/secrets.yml` for
  redaction and `secret.go` for comparing a redacted input with its readable effective value,
  under the documented override exception. Verify saved plans, displayed changes, and state do
  not retain the value. A saved plan currently cannot recover those stripped inputs. Add a
  commented `READPLAN=1` exclusion for its invariant
  template in `invariant/no_drift/test.toml`, following `secret.yml.tmpl`, until plan reload can
  supply them. Exercise secret-value creation through the ordinary deploy path.

Check:

```bash
go build ./... && go test ./bundle/config -count=1
```

The adapter tests need the generated rules from phase 3 (input-only fields fail `TestAll` until
then), so they are part of the phase 3 check.

## Phase 3: generate

Run the generators in the order given in `references/wiring.md` section 3, fill the
`annotations.yml` placeholders for your type, run `./task generate-schema` again, then
`./task generate-check` followed by `git diff --exit-code` after staging the intended generated
changes. The task reruns generators; the diff checks reproducibility. Read
`configs/<plural>.generated.yml` back against the API docs (section 7
of the wiring reference); anything you had to hand-write in `configs/<plural>.yml` that should have
been generated is an upstream annotation to request, if phase 0 did not already.

Check:

```bash
go test ./bundle/direct/dresources -run '^(TestAll|TestNoUpdateResourcesCoverAllFields)$/^<plural>$' -v -count=1
go test ./bundle/direct/dresources -run '^(TestResourceConfig|TestGeneratedResourceConfig|TestConfigFiles|TestResourcesYML.*|TestInputSubset|TestRemoteSuperset|TestNameStableOrOptedOut|TestCreateRecoveryCoverage)$' -v -count=1
```

Require `--- PASS: TestAll/<plural>` in the verbose output; a parent `TestAll` PASS can hide a
missing registration. Require `--- PASS: TestNoUpdateResourcesCoverAllFields/<plural>` only when
the adapter has neither `DoUpdate` nor an override; otherwise record why that check is inapplicable.
Also require: the reproducibility diff is clean, every description for the new resource in
`bundle/internal/schema/annotations.yml` is filled (the annotation test detects regeneration drift,
not unchanged committed placeholders), and both
`acceptance/bundle/refschema/output/<plural>.txt` and
`acceptance/bundle/bitmap/full/output/<plural>.txt` exist (the first `generate-refschema` run
reports the new file as unexpected; run it again).
`python/databricks/bundles/<plural>/` exists exactly when you decided it should in phase 1 item 6:
without a `launchStageOverrides` entry the package is generated; with a `PRIVATE_PREVIEW` or
`PUBLIC_BETA` entry a regeneration removes it.

## Phase 4: tests

Follow `references/testing.md`. Add the canonical acceptance set (`basic` with `Cloud = true`,
`remote-delete`, `deployment/bind/<singular>`, the invariant template and its matrix
entry, the PyDABs support directory when eligible) and extend the completeness tests the wiring
reference lists. Adapt the exemplar and fill any missing coverage; keep `title` lines to one line and
let `print_requests.py`, `replace_ids.py` and `musterr` do the work.

Then prove the tests ran, with the commands in testing reference section 4. `Cloud = true` on the
`basic` directory makes it eligible for a real workspace run: the PR's Integration Tests check
can select changed cloud tests once the PR is open. Section 6 says how to run it locally first
when you have access and want a faster loop.

Check: every applicable proof command lists the named test or resource-subtest PASS, not just a
parent PASS or the absence of `[no tests to run]`; `./task test` passes
locally; once the PR is open, its Integration Tests logs show your cloud `basic` test passing
at the reviewed head. A green aggregate check alone does not prove it was selected or ran.

## Phase 5: bundle-wide decisions

Go through `references/wiring.md` section 5 and make each decision explicitly: run_as, presets,
permissions, UC dependencies, approval prompts in both deploy and destroy, workspace URL, state
fixture, deployment-history allowlist or exclusion. Each decision is recorded where the code records
it: the entry in the test's allow or carve-out list, the approval table entry, the `EnvMatrixExclude`
line, with a one-line comment when the reason is not obvious from its neighbors. "Not applicable"
is a valid decision when that comment says why.

Check: the completeness tests named in that section pass.

## Phase 6: the PR

- Scope: the resource, its registrations, tests, and directly needed helpers. Resource-specific
  wiring in a shared file is part of the change; unrelated fixes, new bundle-wide syntax, and
  engine workarounds for an API gap need a separate PR and design discussion.
- Changelog fragment `.nextchanges/bundles/<plural>.md`, one line.
- Run `.agents/skills/pr-checklist`.
- Description, three sections from the PR template, short; the diff carries the detail:
  - Changes: what the resource is, and its identity and update shape, in two sentences.
  - Why: one sentence.
  - Tests: the acceptance directories, one line. Cloud coverage is visible from `Cloud = true` and
    the Integration Tests check; decisions and API requests live in code comments. Do not restate
    them here.
- Read `references/pitfalls.md` once more against your diff.

Check: the diff touches only the files in the wiring reference plus your acceptance directories.
Compare scope with the exemplar; explain necessary extra mechanisms rather than targeting a line budget.

## When the API changes under you

If the proto changes while the PR is open (an annotation you asked for lands, or a field moves),
bump the SDK in a separate PR, rerun phase 3, and delete the hand-written rule the annotation now
covers. `TestResourcesYMLNoRedundantRules` fails until you do.
