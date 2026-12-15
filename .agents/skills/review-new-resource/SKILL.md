---
name: review-new-resource
description: Review a branch or PR that adds a new bundle resource type to the direct engine, as a maintainer would. Checks scope, API shape and plan semantics first, then adapter contract, wiring completeness, fake server scope, test coverage and whether the tests actually ran, generated-file hygiene and user-facing text. Use when asked to review a change that adds a type to the resources map, or when a review of such a PR should start from the design rather than from line comments.
---

# Review a new resource PR

A new resource should be one focused PR, with a thin SDK adapter and the canonical acceptance set.
Compare its scope with applicable existing resources; extra code is a prompt to inspect the cause,
not a finding by itself. Judge the change against the repo's precedents and the API readiness gate,
not against the author's design; an API-shape gap belongs in the API.

Use the repository's [general PR review](../pr-review/SKILL.md) for collection, situational
awareness, and comment rules. The passes below add resource-specific checks; they do not exempt
copied code from inspection or make related shared-file wiring an automatic scope finding.

Read the author skill's [API readiness gate](../author-new-resource/references/api-readiness.md),
[wiring checklist](../author-new-resource/references/wiring.md),
[testing guide](../author-new-resource/references/testing.md), and
[pitfalls](../author-new-resource/references/pitfalls.md); they are the standards this review applies.

## 1. Collect the change

```bash
TARGET=HEAD                       # or the commit you were given
BASE=$(git merge-base "$TARGET" origin/main)
git diff --stat "$BASE" "$TARGET"
git diff --name-status "$BASE" "$TARGET"
git diff "$BASE" "$TARGET"
```

Use an explicitly supplied base when given. For a stacked PR, use its actual base branch. For a
historical commit already on main, compare it with its original PR base or first parent; its
merge base with today's main is the commit itself and produces an empty diff.
Use helpers and checks that exist at that historical target. Keep later policy requirements
separate from regressions, and mark unavailable infrastructure rather than inventing a caller.

Read every changed non-generated file in full at `TARGET` (`git show "$TARGET":path`). Skim
generated files only to confirm they follow from the source. Do not read existing review comments
before forming your view; read the PR description for intent if you have it.

Keep a changed-file inventory with read/generated/unread status. Read large files separately or
in bounded windows, and retrieve any truncated portion before marking the file read. If required
inspection remains incomplete, label the review partial and list the missing files; do not turn
an uninspected worksheet row into a pass.

If the user asks you to consider their earlier feedback, include resolved and outdated threads
from the requested reviewers when checking follow-ups. Exclude any reviewers the user asks you to
ignore. Judge the current code and the replies before repeating an earlier ask.

Identify the resource: its plural, the config type under `bundle/config/resources/`, the adapter
under `bundle/direct/dresources/`, its `configs/<plural>.yml` and `.generated.yml`, the fake under
`libs/testserver/`, and the acceptance directories.

## 2. Triage before line comments

Compute and write down:

```bash
git diff --numstat "$BASE" "$TARGET"
git show "$TARGET":bundle/direct/dresources/<singular>.go | wc -l
git show "$TARGET":libs/testserver/<discovered-handler-file>.go | wc -l
git ls-tree --name-only "$TARGET" acceptance/bundle/resources/<plural>/
git log "$BASE" -- bundle/direct/dresources/all.go
```

Find two applicable prior resource additions in the history visible at `BASE` (the `all.go` history
is a starting point), then inspect each addition's own diff against its original base. Do not
compare a merged historical target with today's main. Discover actual fake paths: some use a
singular file or share a service file such as `postgres.go`. Count only the new resource's changed
code separately from pre-existing/shared code. Size is a prompt to inspect the cause; comment on
an unnecessary mechanism or unrelated scope you can identify, not a line threshold.

## 3. Required passes

Every pass produces its table for the worksheet, even when empty. A finding needs code you read;
drop anything you cannot point to.

### P1. Scope

Inspect every changed file, including shared files, and distinguish resource wiring or directly
needed helpers from unrelated behavior. A new entry in a generic mutator or message table can be
part of onboarding. Another resource's independent fix, a new bundle-wide syntax feature, or an
engine workaround for an API gap calls for a split/design discussion. Review its behavior even
when requesting a split; the request does not replace correctness review.
Table: `file | belongs to the new resource? | if not, what it changes`

### P2. API shape and plan semantics

Apply the readiness gate to the result. For each row, cite the file and line.

- Lifecycle: `DoCreate` and `DoRead` are required. A Get/List-only API cannot be onboarded as a
  managed resource; check documented singleton update/reset semantics separately.
- Identity: how the engine id is obtained. Client-settable identity fields have matching
  `provided_id_fields` or `updatable_id_fields`; a backend-only id returned by Create needs neither.
  A composed id has a composer and a parser on the config type.
- `KeyedSlices`: a new key function returns a real string field and its actual value on the element;
  non-string fields cannot be looked up.
  A new key built from several fields or from a value the client does not send is a redesign
  comment, pointing at the gate. Preserve the existing `MaterializedFeatureMemberKey` and cluster
  `libraryKey` exceptions in the [engine contract](../../../bundle/direct/dresources/README.md#slice-ordering-keyedslices)
  during maintenance.
- Scalar ordering: input/read normalization is valid only when the list cannot contain unresolved
  references. `PrepareInputConfig` and `PrepareState` must preserve reference-bearing indices;
  paths extracted from original config are later resolved in state. Positional comparison assumes
  GET preserves order; resolve a reordered reference-bearing list's comparison/API shape explicitly.
- `OverrideChangeDesc`: present? Use it as a last resort when YAML cannot express the needed
  logic, following the [engine contract](../../../bundle/direct/dresources/README.md#overridechangedesc).
  Each branch explains why and names the replaced rule when one exists. Raise actual API shape
  or annotation gaps in the readiness discussion; the documented comparisons are examples, not
  an exhaustive allowlist. Preserve the existing materialization-set behavior during maintenance.
- `configs/<plural>.yml`: every hand-written rule has a comment naming the API behavior; rules
  that mirror `IMMUTABLE`, `OUTPUT_ONLY` or `INPUT_ONLY` are bridges, so the comment also names
  the annotation the proto lacks. For a non-echoed setting, distinguish automatic suppression when
  absent from `RemoteType` and old equals new from a field present there that needs an ignore rule.
  Values echoed under another path must be exposed by `DoRead`, not hidden with an ignore.
  Whether the upstream request was filed is a question to the author, not something the description
  has to state.
- `configs/<plural>.generated.yml` and `apitypes.generated.yml`: the type picked is the resource
  type, not a request type; input-only and output-only fields match the API docs.
- `DoUpdate`: a documented partial update is valid when all other fields have immutable rules;
  `feature.go` updates only description. Missing classification or a removal-only membership update
  in a new resource is a design question. Preserve the existing
  [`materialization_set` exception](../../../bundle/direct/dresources/README.md#no-update-or-a-partial-update).
  For both `*` and enumerated masks, verify the API accepts every path
  sent and the intended fields actually change: cite the API docs, server mask validation, or a
  cloud update. If `*` merges omitted fields, verify the adapter serializes the API's explicit
  clearing values and the cloud-enabled `basic` test clears one then plans cleanly. A static list or accepted
  mask is not proof of replacement or clearing. Preserve the existing
  [Postgres mask exception](../../../bundle/direct/dresources/README.md#update-mask) during
  maintenance. A new resource whose API rejects both `*` and unpopulated static entries needs
  readiness check 2.6's upstream ask. Missing evidence is a question, not a pass.
- Every ignore rule, hand-written or generated: what does ignoring this field cost the user, and
  how do they restore intended state if it drifts? An `ignore_remote_changes` on a field the user
  sets, or an `ignore_local_changes` anywhere, needs that answer in a comment.
- Check observed state as well as echoed input: a stored last-submitted path can stay unchanged
  after an external move while an ignored effective-path field reports the drift. Trace how the
  adapter restores each configured value after an out-of-band edit.
- For etags, distinguish a plan-time concurrency precondition from saved-state drift detection.
  Check the token's source, persistence/export/load/bind, saved-plan rehydration, and covered fields.
  Dashboards are the precedent for ordinary-deploy protection: `CheckDashboardsModifiedRemotely`
  warns on plan and blocks ordinary deploy unless `--force` is given. Re-planning must not adopt
  the remote token as a new baseline. Sending a plan-read token alone misses this protection. Genie Spaces
  omit the Update precondition for a documented backend reason; distinguish that from the warning
  policy. Follow readiness check 2.11 for the full flow.
- Sibling resources: if another resource manages the same kind of object or the same service
  (an older API generation, a related type in the same package), list where this one behaves
  differently (approvals, presets, URL, fix-ups) and ask whether each difference is intended.
- Long-running calls: id returned before polling, polling in the wait hooks; inline waits carry a
  comment that explains why the hook does not fit. An operation may be polled in a hook only when
  its name can be reconstructed from the hook inputs; operation names are not persisted. If
  `WaitAfterCreate` does work reflected in state, check that `StateBeforeWait` leaves that work
  unrecorded until it succeeds, following the README's async section.
- Composed identity under a renameable UC parent: `parent_id_fields`, `IDFromState`, and
  `DoUpdateWithID` must support following the parent's rename, separately from an explicit move.
  Check construction too: without an override, `DoUpdateWithID` requires genuine
  `updatable_id_fields`; parent fields alone are rejected. Flag an unsupported combination for
  separate design, rather than requesting a dummy field or an unrelated override.
- Secrets: `sensitive_fields` covers authored and readable effective values. `INPUT_ONLY` is a
  diff rule, not redaction; verify saved/displayed plans and state do not retain secret values.
  Until saved-plan reload can recover write-only inputs, require a commented `READPLAN=1`
  invariant exclusion following `secret.yml.tmpl`, plus ordinary-deploy value coverage.
Table: `item | finding (file:line) | verdict: fine / ask upstream / redesign at API`

### P3. Adapter contract

Check against `bundle/direct/dresources/README.md` and the `IResource` interface in `adapter.go`:
one SDK call on the normal create/update/delete path; SDK errors without duplicate resource
context; `recoverCreate`, `recoverStampedCreate` or `retrySafe(err)` on applicable failed creates, or a justified
`createRecoveryOptOut` entry. These recovery helpers may read and retry; check
`TestCreateRecoveryCoverage` rather than flagging them as extra calls or wrapped errors. No nil checks on
arguments the framework guarantees; `DoCreate` and `DoUpdateWithID` return a nonempty id from the
response/operation or a stable client-chosen identity when Create has no body (secret scopes).
The framework rejects an empty id before saving state, so no duplicate check is needed unless it
adds useful error context. `OverrideChangeDesc` receives nil remote state when the object is in
state but missing remotely; check that path rather than applying the non-nil argument rule to it.
`RemapState` is a trivial copy; remapping lives in `DoRead`;
`Exists` uses `apierr.IsMissing`; an unsupported `GetURL` returns `"", false` with the actual reason,
which may be a missing API-name/UI-UID mapping even when a UI page exists. Marshal methods on the
config type have the right receivers.
Table: `method | contract point | ok? (file:line)`

### P4. Wiring completeness

Walk the wiring checklist. For each row: present, absent with a justifying comment, or absent.
Check the state fixture (`AssertFullResourceCoverage`), invariant matrix registration
(`TestInvariantConfigsListed`), deployment-history allowlist or exclusion, approval table,
URL plus its command tests, UC dependency capture, run_as, and presets decisions. For URLs, follow
the wiring reference's workspace URL identity checks: verify first-party route/identifier evidence,
the actual state/reference/lookup path, external parents and both summary/open entry points. Do not
count a static pattern, a response UID or a proposed helper as working URL support. Grants/permissions
need derived `all.go` registrations, service/identity maps, grants merging where supported, and
acceptance/invariant coverage; exposing the config field alone is insufficient. A new entry in
`UnlistedInvariantConfigs` hides execution rather than satisfying the matrix requirement.
`approvalTable` in `bundle/phases/approval.go` holds both prompts and documented destroy
exceptions; `TestApprovalTableEntries` checks the listed entries.
Table: `checklist row | present? (file:line) | if absent: justified?`

### P5. Fake server

Size against precedent; create, read, update, delete, server-assigned fields, and input validation
and error contracts the CLI tests need in the stateful handler, including missing-parent and
duplicate errors. JSON error bodies with `error_code`; no failure triggers in fixture data; a
pending operation path if the API is asynchronous. GET omits fields verified not to be returned by
the API, including those awaiting an `INPUT_ONLY` annotation; check the evidence and whether
`RemoteType` needs a temporary bridge under readiness check 2.3. Generic CRUD comparisons filter
ignored fields, so require a resource-specific plan/no-drift case and an applicable local-change
case for that bridge. Inspect additional field-combination,
cascade, or error-aggregation policy for a CLI need and a server source reference or `Cloud = true`
test that establishes its semantics. Keep necessary local validation even when it goes beyond CRUD.
Table: `behavior modeled | needed by the CLI? | evidence (CLI test; server ref/cloud for additional policy)`

### P6. Tests and whether they ran

- Canonical set present: `basic` with `Cloud = true`, `remote-delete`,
  `deployment/bind/<singular>`, invariant template, PyDABs support dir when eligible. A separate
  cloud-only directory duplicating `basic` splits one behavior across two directories, which
  `.agents/rules/testing.md` forbids.
- The bind test plans and deploys after `bind`, destroys after `unbind`, and reads the object
  afterwards to show it survived; summaries alone do not catch a wrong stored id or a stale entry.
- Invariant template registered in `acceptance/bundle/invariant/test.toml`; migrate and
  auto-migrate exclusions added for new direct-only types. Those suites replay captured state
  for a closed Terraform migration set; they do not run an older engine.
- `out.test.toml` files show expected eligibility and matrix values. They omit options such as
  `RecordRequests`, and multi-condition exclusions are evaluated at runtime; inspect inherited
  `test.toml` files and actual variant output too. Bind tests inherit cloud eligibility from
  `deployment/test.toml` unless overridden and need a deliberate DMS/history-output decision.
- Where a field triggers recreate, it is executed, not only planned; `print_requests.py` shows
  the delete and create. In-place updates are required only when supported.
- Scripts: `trace`, one-line `title`, `musterr`, `print_requests.py`, `replace_ids.py`, projection
  of API output; no inline `jq` on the request log; no `[[Server]]` stub for a route the fake models.
- Goldens: no unresolved `${resources...}`; no full API dumps. A golden that shows a failed
  operation reported as success, an object left behind after destroy, or an error swallowed is a
  finding even when the cause is pre-existing engine behavior: the test must not enshrine it.
- Deployment history: inspect each `DMS=true` exclusion's reason. When the type is absent from
  `dmsResourceTypes` in `libs/testserver/bundledeployments.go`, ask whether the backend allowlist
  change is tracked. Other exclusions may concern a particular config or operation; do not infer
  service support from the exclusion alone. Missing justification is a question.
- Unit tests: the input returned by `testDeps`, or `testConfig` when no callback exists, populates
  every field; the callback replaces `testConfig`. Completeness-list tests updated rather than
  special-cased (`run_as_test.go`, `apply_bundle_permissions_test.go`, `workspace_open_test.go`,
  `all_test.go`). Check whether a new type-specific harness branch can use the existing fixture
  or registration mechanism before requesting a special case be removed.
- Cloud coverage: the `basic` directory (or the directory that plays its role) has
  `Cloud = true` in its `out.test.toml`. Inspect actual Integration Tests logs at the reviewed
  head: selection is capped, and `CloudEnvs`/`CloudSlow` can skip selected tests. Confirm the
  resource test has a passing execution in the intended environment. A green aggregate check
  or a checked-in golden alone is not proof; report missing execution evidence as unverified.
- Bundle-wide behavior the resource opted into (a dev-mode preset such as a prefix or a paused
  schedule, run_as rejection, UC dependency capture, approval prompts) has an acceptance test that
  shows it; a unit test alone is a comment.
- Content coverage: a description-only update does not verify replacing the main nested payload.
  Check a content edit, optional-field removal, remote drift repair, and a subsequent clean plan;
  etag protection needs an edit before planning that warns on plan and blocks ordinary deploy,
  plus explicit overwrite and a clean plan afterward. Re-planning alone must retain the warning.
  For saved plans, test edits both before and after saving: `--plan` skips `PreDeployChecks`, so
  verify applying a plan that already contains drift still requires explicit overwrite consent.
  Also check it rejects a concurrent edit after JSON reload.
  A forced apply must still reject an edit made after planning; check that the fake rejects
  stale supplied etags instead of only generating new ones.
  Reproduce a suspected gap against the sibling before calling it a new-resource regression.
  Check serialized tokens and outgoing requests; a typed config assignment alone does not prove
  the plan/apply path carries the token. Identify shared engine gaps separately.
- Any claim in this review that a test exists, or that a file does something, cites `path:line`
  you read. Verify counts with a command before stating them.
Table: `expected test | present? | ran? (out.test.toml / CI check) | note`

### P7. Generated files and descriptions

`annotations.yml` has real descriptions for the resource and its fields and was regenerated, not
pasted. The annotation test catches regeneration drift, not unchanged committed placeholders;
inspect the new resource's descriptions. Match `jsonschema.json`, validation, refschema, bitmap,
direct rules, and PyDABs output to their commands in wiring section 3; `generate-schema` alone
does not produce them all. Launch stage: the
resource-level `x-databricks-launch-stage` comes only from `launchStageOverrides` in
`bundle/internal/annotation/preview.go`, so a resource without an entry ships in PyDABs whatever
its fields' stages, like every non-Postgres resource today. Whether that is intended is a question
to the author, not an upstream ask.

Check that the chosen resource stage matches intended bundle and PyDABs availability. An override
may intentionally match the API's stage, as PostgresDataApi's private-preview override does; removing
it would publish the Python package. Trace field labels, the resource type's stage, and PyDABs
registration separately. Likewise, a planner ignore rule does not hide an input from schema;
read the proto's `IDENTIFIER` annotation and `annotation.Descriptor.OutputOnly` before asking for
an API annotation change or another schema transform. The local schema annotation
`x-databricks-field-behaviors_output_only` already supports hiding a field from authored input.
Table: `generated file | consistent with source? | note`

### P8. User-facing text

Changelog fragment under `.nextchanges/bundles/` in the required one-line form; approval messages
short and actionable; error strings without trailing punctuation. Check the PR description against
the diff at `TARGET` using the description rules in `../pr-checklist/SKILL.md`: a claim the code no
longer matches, or an omitted user-visible change, is a finding. Decisions, API requests and test
runs need not be repeated from code, tests or review evidence; that does not waive checking the
claims the description makes.
Table: `text (file:line) | issue | suggested wording`

### P9. Comments and size

Comments on the adapter explain what the API does, not how the engine works. Multi-paragraph
comments, comments that restate code, and comments describing planner internals get a "delete" or
"move to the README" comment. Prose titles in scripts get the same.
Table: `location | what the comment explains | keep / delete / move`

### P10. Consistency with siblings

Apply the readiness caveats before copying an exemplar, including the existing materialization-set
and cluster-library exceptions in P2. Open siblings and search for existing helpers: for example,
`resolveThreePartName` in UC dependency capture and `feature_spec_setup` in bundle script setup.
Inspect repeated mechanisms and divergent copies for concrete bugs or maintenance costs. Reuse
an applicable existing helper by name; a small related helper may be justified with the resource.
Repetition, matching shape, or a different shape alone is neither a finding nor an exemption.
Keep unrelated refactors separate. The per-resource `<resource>_fields()` projection in the directory's
`script.prepare` is required when printing an API GET response; request it when missing, as
`.agents/rules/testing.md` requires.
Table: `block (file:line) | sibling/helper inspected | behavior or maintenance concern | action/reason`

Skip formatting, identifier naming, anything a linter catches, defensive-check debates beyond what
P3 lists, and requests to duplicate decisions or test-run logs in the PR description.

## 4. Red flags

Investigate these before line-level details. Confirm the concrete behavior before commenting;
a size or pattern alone does not establish a problem.

| Seen in the diff | Means |
|---|---|
| New `KeyedSlices` key assembled from several fields or a non-field name | Ask the API for a key field; preserve the existing materialization-set and cluster-library exceptions when maintaining them |
| `OverrideChangeDesc` in a new resource | Inspect why YAML cannot express the behavior; raise actual API shape or annotation gaps upstream, following the [engine contract](../../../bundle/direct/dresources/README.md#overridechangedesc) |
| New `DoUpdate` leaves mutable config fields without update or recreate behavior, or only removes members | Ask for supported update semantics and classification; a static partial mask with immutable remaining fields is valid, and materialization-set's existing removal-only behavior is an exception |
| Hand-written `recreate_on_changes` or `ignore_remote_changes` without a comment and upstream ask | Annotation missing in the proto |
| A mirror config struct rather than the embedded SDK type | Schema drifts from the API |
| Fake over ~150 lines, or validating field combinations | Inspect for backend policy modeled locally; size alone does not establish it |
| More than five acceptance directories for one resource | Check whether they cover distinct CLI behavior or repeat backend validation |
| Invariant template without a matrix entry | Dead test |
| Approval entry without a destroy message or documented exception | Check `approvalTable` and `TestApprovalTableEntries`; destroy may lose the warning |
| Engine or `libs/structs` changes in a resource PR | Inspect whether they are an API workaround or an independently needed shared fix; review behavior and discuss scope |

## 5. Write the comments

Every confirmed problem gets a comment; no target count. Each comment points at one line, states
the behavior with a concrete input and outcome, names the precedent or rule it relies on, and ends
with the change or the question. One to three sentences, plain, no headings or severity labels
inside the comment. Prefer a question where the author may know something you do not. No praise,
no verdict, no summary.

Order: wrong behavior users can hit first, then design, scope and duplication, then tests, docs and
wording, following general `pr-review`. Raise each root cause once and name other instances in
that comment. Use the review body for cross-cutting asks such as a scope split or a design question
that spans files, and for a description finding with no changed code line. Asks to
repeat decisions, API requests or test runs in the description are not comments; the inline
comment on the rule, mask or exclusion is where that fact lives. Report incorrect description
claims and omitted user-visible changes under P8. Follow `pr-checklist` when proposing replacement
description text.

Before printing, re-check every comment against the code, drop any that misread it, and make sure
every worksheet problem row is either a comment or listed under "Not raised" with the reason.
Then read existing PR threads, including relevant resolved/outdated replies, and remove repeated
asks or acknowledge evidence that already answers them. Reply to an existing unresolved concern
when appropriate instead of opening another thread. Cite the source and behavior behind the ask;
a readiness section number alone does not establish a bug.

## 6. Output

Print, do not post:

```
## Inline comments

### path/to/file.go:LINE
<comment>

## Review body
<cross-cutting asks or PR-description findings, or nothing>

## Evidence (not for posting)
- path/to/file.go:LINE: <what backs each comment>

Not raised:
- <worksheet row>: <why>

## Worksheet (not for posting)
<the tables from P1 to P10, plus the triage numbers>
```

Use line numbers from `TARGET`. Only post if asked, and never to a PR you were told to dry-run.
