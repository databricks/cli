# API readiness gate

Run this before writing any CLI code. The bundle engine derives most of its plan behavior from
the API's proto annotations, so a gap in the API becomes hand-written resource code, and a gap in
the API's shape becomes engine workarounds. Resolve shape problems upstream before implementing
the resource; small annotation bridges are allowed by the ASK checks below. The API is often
still in preview, when changing the proto costs less than carrying a workaround.

Each check ends in one of three verdicts:

- **STOP**: do not start the CLI work until the API changes. Draft the note in section 4.
- **ASK**: record the API request, file it when authorized, continue in parallel, and carry a small,
  commented hand-written rule until the annotation lands. The comment names the API behavior and request.
- **NOTE**: record the decision in your notes; the code carries it from phase 2 on. No API change
  needed.

## 1. How the CLI consumes the API

- Proto `google.api.field_behavior` values reach `.codegen/cli.json` as `behaviors` on each field:
  `IMMUTABLE`, `INPUT_ONLY`, `OPTIONAL`, `OUTPUT_ONLY`, `UNORDERED_LIST`. `REQUIRED` and
  `IDENTIFIER` are not carried as field behaviors. Command metadata still has identity hints such
  as `required_in_url_fields`, `is_path`, and `required`; use those to find the request fields,
  then confirm resource identity and annotation semantics in the proto when available.
- `./task generate-direct` turns those into `bundle/direct/dresources/configs/<plural>.generated.yml`:
  `OUTPUT_ONLY` and `INPUT_ONLY` become `ignore_remote_changes` (reasons `spec:output_only`,
  `spec:input_only`); `IMMUTABLE` becomes `recreate_on_changes` (reason `spec:immutable`). A
  behavior on a container field applies to every child.
- Only fields that are part of the resource's state (listed in
  `acceptance/bundle/refschema/output/<plural>.txt` as `STATE` or `ALL`) get rules.
- The generator picks the API type for a resource by field overlap and writes it to
  `apitypes.generated.yml`. When the heuristic picks a request type instead of the resource type,
  pin the right one in `apitypes.yml` with a one-line reason.
- Other behaviors are hand-written in `configs/<plural>.yml`, for example `provided_id_fields`,
  `updatable_id_fields`, `stable_output_fields`, `backend_defaults`, `sensitive_fields`, and
  `parent_id_fields`. Read `ResourceLifecycleConfig` in `bundle/direct/dresources/config.go` for
  the supported rules; this list is not exhaustive. Each hand-written rule records a fact about
  the API the proto could not express. Give it a comment naming that behavior.

## 2. Checks

### 2.0 Managed lifecycle

**Check.** The API supports creating and reading the managed object, or the singleton
update/reset lifecycle in check 2.13. `NewAdapter` requires `DoCreate` and `DoRead` even when
singleton creation maps to Update.

**Verdicts.** Get/List-only APIs without Create or a documented singleton update/reset lifecycle:
**STOP**. They cannot supply the required `DoCreate`. For an existing object, use a lookup variable
only when `bundle/config/variable/lookup.go` already has a resolver for that type; new lookup
support is a separate change. An API with no Update can still qualify under check 2.6.

### 2.1 Identity

**Check.** The resource has one stable identifier the server returns on GET and accepts on GET,
Update and Delete. Best: a `name` field marked `IDENTIFIER` (AIP-122, AIP-203). If the client picks
the ID, the Create request carries `<resource>_id` and the entity's own ID field is `OUTPUT_ONLY`
(AIP-133).

**Verify.** In the proto: `rg -n "IDENTIFIER|identifier: true|identifier_field_names" <proto>`;
identity may be declared on the field or in the file-level resource option
(`databricks.api.resource` with `identifier_field_names`). Read the Get request's path parameters.
Command/path metadata in `cli.json` can identify request fields, but does not carry the proto's
`IDENTIFIER` behavior or file-level resource option.

Distinguish the bundle's read-only `ID` (the deployed identity used by summary, bind and destroy)
from an optional create-time `<resource>_id`. The latter can be omitted before create and supplied
later; it does not replace `ID`. A proto `name` annotated `IDENTIFIER` is not a missing
`OUTPUT_ONLY` annotation: Update may use it to identify the resource. Check the proto before
requesting an annotation change that would contradict its role.

**Verdicts.**
- One client-settable identity field, returned on GET: **NOTE**. Return the known identity from
  `DoCreate` when Create returns no body, as secret scopes do. Declare that state field in
  `provided_id_fields` (recreate on user edits) or `updatable_id_fields` (rename in place, needs
  `DoUpdateWithID`).
- A stable server-assigned id returned by Create or its operation and accepted by the resource
  methods: **NOTE**. Return it from `DoCreate`; the framework persists the engine id separately
  from state fields and exposes the bundle id as read-only. Do not add an identity rule for a
  backend-only field absent from state. Check 2.7 separately if the id arrives only at completion.
- Parent plus leaf id on the Create request, with the resource carrying only the server-derived
  `name` (the AIP-133 shape): **NOTE**. The config type wraps `parent` and `<resource>_id` around
  the embedded resource, both go in `provided_id_fields`, and the engine id is the returned `name`.
- An id the client may set or leave for the server to assign: **NOTE**, treat it as user-provided
  (`provided_id_fields`); if the user later sets a different value the resource recreates.
- Two or more fields together identify the resource (for example an object type plus an object id
  in the URL): **ASK** for a single `name`, and in the meantime compose the engine ID from the
  components with a small pair of helpers (`<Resource>ID(...)`, `Parse<Resource>ID(...)`) on the
  config type. Use `provided_id_fields` for components whose user edits recreate the resource.
  For a UC parent that moves its children when renamed, use `parent_id_fields` and implement
  `IDFromState` plus `DoUpdateWithID` so following a parent rename only re-keys state when no
  other change is needed. `configs/secrets.yml` and `ResourceSecret` show the distinction; test
  parent renames as well as an explicit move to another parent.
  Constructor constraint: without `OverrideChangeDesc`, `NewAdapter` accepts `DoUpdateWithID`
  only when `updatable_id_fields` is nonempty; `parent_id_fields` alone does not satisfy it.
  Only classify a field as updatable when its own edit truly renames in place. Secret's existing
  override handles its write-only value independently; it is not a parent-rename workaround.
  If there is neither a genuine updatable identity field nor an independently justified override,
  record this CLI limitation and resolve it in a separate design/PR before implementing.
  Do not add a dummy rule or unrelated override to pass validation.
- No usable stable identifier can be obtained for subsequent resource operations: **STOP**.

### 2.2 Repeated fields of resource-like elements

**Check.** Every `repeated` message field whose elements have their own lifecycle (they are created,
updated or deleted individually, carry server-assigned ids, or appear in other RPCs) is either keyed
by one client-settable field per element, or expressed as a list of resource names (AIP-144,
AIP-124). Lists of plain settings (tags, column names, notification addresses) need no key.

**Verify.** For each `repeated` field in the resource message, open the element type. Does it have a
field the user sets that is unique within the list and echoed on GET? Is the list's order
preserved by GET? The API docs often say "order is not significant"; that is a key requirement, not
an excuse.

**Why.** The engine pairs list elements by a key (`KeyedSlices`) and then looks elements up by
`field=value`. The key must be a real string field present in config, state and the GET response;
non-string fields are skipped by lookup. A key
composed from several fields, or a value the client cannot set, cannot be looked up, and the
resource then needs plan overrides that reimplement value-dependent classification. Pattern rules
such as `recreate_on_changes: members[*].field` can still match; failed old/remote value lookups
break comparisons such as remote-already-set and ignore-remote-changes when old equals new.

Preserve the existing `MaterializedFeatureMemberKey` and cluster `libraryKey` exceptions described
in the [engine contract](../../../../bundle/direct/dresources/README.md#slice-ordering-keyedslices).
A new resource still needs the key shape checked here.

**Verdicts.**
- Message elements keyed by one user-set string field: **NOTE**. Declare it in `KeyedSlices`.
- Scalar resource-name lists: **NOTE**, but do not use a field-based `KeyedSlices` key for a
  scalar element. When order is insignificant and GET reorders, normalize both the input and
  remote paths only for lists that cannot contain unresolved references, as grants does for
  privilege enums. Preserve reference-bearing indices through `PrepareInputConfig` and
  `PrepareState`: references are extracted from original config and resolved by those paths.
  If GET reorders a reference-bearing list, resolve that comparison/API shape before onboarding;
  sorting unresolved input, even a copy, is unsafe. Preserve meaningful order.
- Elements with a lifecycle but no single key, order not preserved: **STOP**. Ask for a
  client-settable key field on the element (the pattern of `task_key` on job tasks), or for the
  list to become resource names. Do not build a composite key. Do not propose an engine change.
- Elements that only exist as part of this resource and have no identity at all (pure config):
  **NOTE**, positional diff is fine when GET preserves order. Otherwise apply the reference-safe
  normalization constraint above.

### 2.3 Inputs round-trip

**Check.** Every field the client sends on Create or Update is returned by GET with the same value,
or is annotated `INPUT_ONLY` with a reason (write-only secrets are the legitimate case).

**Verify.** Compare the Create body with the GET response in the proto or API docs. In `cli.json`
look for `INPUT_ONLY`. Quote the annotation line for every field you classify; a doc comment that
says "not returned" or "input only" on a field annotated `OPTIONAL` is an ASK, not a NOTE, because
the generator reads annotations, not prose. After generation, `configs/<plural>.generated.yml`
lists annotated non-echoed fields under `ignore_remote_changes` with `spec:input_only`.
For a non-echoed setting awaiting that annotation, inspect `RemoteType` before adding a bridge.
If the field is absent, the planner already suppresses its remote difference when old equals new;
`TestResourcesYMLNoRedundantMissingInRemote` rejects a redundant manual ignore. If the field exists
in `RemoteType` but GET omits it, a commented `ignore_remote_changes` bridge can be needed until
the generated rule covers it. A field echoed under another path belongs in `RemoteType`, populated
by `DoRead`; hiding it as missing would discard real drift.

For secret values, also declare `sensitive_fields` in `configs/<plural>.yml`, including any
readable effective-value field. `INPUT_ONLY` does not enable redaction. Follow
`configs/secrets.yml` for redaction and `secret.go` when a readable effective value must be
compared with a redacted input, under the
[documented override exception](../../../../bundle/direct/dresources/README.md#overridechangedesc).
Verify displayed and saved plans plus persisted state omit the secret.
Saved-plan reload currently cannot recover stripped write-only inputs; add a commented
`READPLAN=1` invariant exclusion following `secret.yml.tmpl` until that path can supply them,
and test value creation through ordinary deploy.

**Verdicts.**
- All inputs echoed, or non-echoed ones annotated: **NOTE**.
- An echoed input is only the last submitted intent, while a different field reports the current
  value (for example `parent_path` versus `effective_parent_path`): **ASK** how out-of-band edits
  are detected. Echo equality alone does not prove drift detection. Compare the observed value in
  `DoRead`, with documented normalization, and test an external edit followed by plan and deploy.
  Preserve explicit clearing semantics: when an empty input stops managing that setting, replacing
  it unconditionally with the effective value would introduce permanent drift after clearing.
- A field is not echoed and not annotated: **ASK** for the annotation (or for the field to be
  echoed). Apply the `RemoteType` check above before adding a hand-written ignore for a setting.
  Do not hide the resource's main content: ignoring it disables drift detection for exactly what
  the user cares about.
- The main content is echoed but re-serialized by the server (reformatted document, re-keyed ids):
  **ASK** for a stable representation. Decide with the API team, before the PR, how drift is
  detected: a canonical form the adapter produces in `DoRead`, a server-provided hash, or an
  etag. A file reference for such a payload is part of correctness here, not convenience syntax.
- An input field the server rejects on Create or Update whenever it is set: **ASK** to remove it
  from the public surface or to implement it; check the create and update validators, not only
  the proto.
- Whole configuration blocks are not echoed (the server keeps the intent private): **ASK** loudly.
  The engine cannot detect drift on them at all; document that limitation alongside the adapter's
  field classification, whether suppression is automatic or declared.
- A field is returned only when a query flag asks for it: **NOTE**, and `DoRead` must pass the
  flag. If the server also rewrites the value (reformats a document, re-keys ids), the round-trip
  can never settle: **ASK** for a stable representation, and decide with the API team whether the
  bundle or the server owns that content.

### 2.4 Immutable fields

**Check.** Every field the API rejects a change to is `IMMUTABLE` (AIP-203). Fields that are
immutable only in some states must not carry the annotation; document the condition instead.

**Verify.** Compare `IMMUTABLE` in the proto with the Update method's documentation and, if you
have access, with the server's validation code. Internal proto comment markers such as
`(--[Create:REQ Update:IGN]--)` describe create-only behavior the annotation does not carry; they
are evidence for an ASK, not a substitute for the annotation. After generation, each one appears in
`configs/<plural>.generated.yml` under `recreate_on_changes` with `spec:immutable`.

**Verdicts.**
- Annotated: **NOTE**.
- Not annotated but documented as create-only: **ASK** for the annotation; carry a hand-written
  `recreate_on_changes` rule with a comment naming the API behavior, and remove it once the
  generated file covers it.
- Immutable only in some states (settable once, or fixed only after a sub-object exists): no
  annotation and no recreate rule, which would also fire on the allowed transition. **NOTE** when
  the API documents the condition; **ASK** for documentation when the only evidence is a server
  validator. Either way, a later change fails at deploy with the server's error; test the allowed
  transition in the cloud-enabled `basic` test.
- The API has a "cannot be changed" rule nobody has written down: **ASK**, and test it against a
  live workspace before relying on it.

### 2.5 Server-computed fields

**Check.** Timestamps, status, server-assigned ids and derived values are `OUTPUT_ONLY`. A
user-settable field with a server default stays `OPTIONAL`; the default is documented.

**Verify.** `cli.json` `behaviors`; generated `ignore_remote_changes` with `spec:output_only`.

**Verdicts.** Annotated: **NOTE**. A computed field left unannotated: **ASK**; expect a phantom diff
on every plan until it is fixed, and cover it with a hand-written rule in the meantime. A field the
user may set that is wrongly marked `OUTPUT_ONLY`: **ASK**. The generated rule suppresses remote
drift when the authored value is unchanged, so the bundle can miss an external edit. Schema/model
generation also treats output-only fields as unavailable input. Explicit local edits can still be
planned; do not describe this rule as unconditionally ignoring user edits.

A server-filled field annotated `IMMUTABLE` instead of `OUTPUT_ONLY` (a derived `name`, a
server-assigned id) is an **ASK** for the right annotation, but as long as the config never sets it
no hand rule is needed: the planner treats "unset in config and state, set remotely" as a backend
default and skips it, so the generated recreate rule does not fire on its own. Confirm with a plan
against the fake after the first deploy.

### 2.6 Update semantics

**Check.** Update documents whether `update_mask: "*"` replaces or merges omitted fields
(AIP-134), or documents a closed list of updatable fields. Everything the user can set is either
updatable, including clearing optional values, or `IMMUTABLE`.

**Verify.** The Update request has a `FieldMask`; the docs state whether `*` is accepted and how
fields are cleared. Try an update and removal of an optional value against a live workspace;
some services accept the mask but merge omitted values or ignore fields. Inspect the serialized
SDK request as well as GET and the subsequent plan.

**Verdicts.**
- `*` replaces omitted writable fields and every field is updatable or immutable: **NOTE**. The
  adapter sends `*`.
- `*` is accepted but merges omitted fields: **NOTE** only when clearing is supported and the
  adapter sends the API's clearing values explicitly, using the SDK's supported force-send or
  null mechanism where needed. `secret.go` force-sends Comment so an empty string clears it.
  Clear an optional value in the cloud-enabled `basic` test and require a clean subsequent plan. If the
  SDK or backend cannot represent clearing an otherwise mutable field: **ASK** for supported
  clearing semantics; mask acceptance alone does not pass this check.
- A documented static field list: **NOTE** if every path is accepted with the actual request body,
  including clearing optional values. The adapter sends that list, never a list derived from the
  plan.
- `*` cannot be used and a static list fails when the body omits optional fields: **ASK** for
  supported mask and clearing semantics that honor config omissions. Do not derive a new mask
  from the plan to work around this. Preserve the existing
  [Postgres mask exception](../../../../bundle/direct/dresources/README.md#update-mask) during
  maintenance; it is not an onboarding precedent.
- `*` accepted only by an internal code path, or the public doc says it is unsupported: **ASK**
  for public documentation of `*` or of the closed list, and read the server's mask validator, not
  only the proto comment.
- A mask path the server rejects depending on the resource's state (a list field on a resource
  that has no principal, for example): **ASK**; a static mask then fails for some resources, and
  the comment on the mask says which.
- A full-body PATCH or PUT with no mask: **NOTE** if the server treats absent fields as cleared (that
  is full replacement). If absent fields keep their old value, removing a field from config can
  never clear it: **ASK** for a mask or for documented clearing semantics, and test clearing in the
  cloud-enabled `basic` test.
- No Update at all: **NOTE**. Do not write `DoUpdate`; declare every settable field immutable so the
  planner recreates. A test in the repo checks this.
- Update exists but can change only a subset of what Create accepts, with no annotation telling
  the two apart: **ASK** for `IMMUTABLE` on the rest (2.4).
- Membership changes only through custom add/remove methods, or an update that can remove members
  but not add them: **ASK** for full replacement through the standard Update (AIP-144). Until it
  lands, do not implement `DoUpdate`: every change recreates the resource, and the adapter's doc
  comment says so. If a
  recreate is unacceptable for this resource (it drops data that takes hours to rebuild), that
  turns the ASK into a **STOP**. Never classify changes in Go to work around it.

Preserve the existing `materialization_set` exception described in the
[engine contract](../../../../bundle/direct/dresources/README.md#no-update-or-a-partial-update);
it is not an onboarding precedent for a new removal-only endpoint.

### 2.7 Long-running operations

**Check.** A Create or Update that returns an operation declares `operation_info` (AIP-151) and the
resource id is available from the Create response or the operation metadata before the operation
completes.

**Verify.** `rg -n "operation_info" <proto>`; read the operation's metadata type.

**Why.** The engine persists the id right after `DoCreate` returns and polls afterwards in
`WaitAfterCreate`. If the id exists only in the final response, the adapter has to wait inline and
an interrupted deploy leaves an untracked resource.

**Verdicts.** Id available early: **NOTE**, use the wait hooks. Id only at completion: **ASK** for
the id in metadata; until then wait inline and say in the adapter comment why the hook does not fit.

The wait hooks receive the resource id and configured state, not a persisted operation name.
Poll the resource in the hook, or poll the operation only when its name can be derived from those
inputs. If neither can report completion, **ASK** for that contract; do not assume a waiter can
be rebuilt from a resource id. An existing inline waiter does not prove the id was unavailable.
If the resource has no
`state` field (AIP-216) that reports a failed or pending operation, a failure is indistinguishable
from "still running" or, for a failed delete, from success: **ASK** for a `state` on the resource
that the hooks can read. Also read the operation message: an operation that reports `done` without
setting `error` when the work failed makes the SDK waiter return success; that is an **ASK** for a
correct `error` on the operation, and until then the adapter must inspect the resource state after
the wait.

### 2.8 Delete semantics

**Check.** Delete returns `NOT_FOUND` for a missing resource unless `allow_missing` is set, and
either completes synchronously or is an operation with a documented completion signal (AIP-135).
The declared error codes are on the RPC's `error_codes` list in the proto; a status enum with a
pending-delete value is the usual hint that delete is asynchronous or soft. If Delete is refused while child objects exist, the children must be bundle resources the engine
can order through `lifecycle.depends_on` or references; otherwise `bundle destroy` cannot succeed
without manual steps. Say which in a comment on `DoDelete`.

**Verdicts.** Standard: **NOTE**. Async delete with no completion signal, or a soft delete that
keeps the resource readable for a while (GET still returns it, perhaps in a trashed or deleting
state): **ASK** for a documented completion contract; implement `IsGone` on the terminal state and
`WaitAfterDelete` as the repo's existing resources do, and cover delete-then-recreate in the
cloud-enabled `basic` test.

`IsGone` marks an object as already deleted during delete planning and confirms it is gone after
a failed `DoDelete`. `WaitAfterDelete` performs deletion waits. Normal planning still needs
`DoRead` to report a missing object. For a readable terminal soft-delete state, follow the
dashboard adapter: translate that state to `apierr.ErrNotFound` in `DoRead` so an out-of-band
deletion plans a create.

### 2.9 Read after create

**Check.** GET returns the resource when Create (or its operation) completes, or after a documented
visibility delay covered by `WaitAfterCreate`.

**Why.** The planner treats a 404 on read as "gone" and plans another create.

**Verdicts.** Immediate: **NOTE**. Documented lag: **ASK**, and make `WaitAfterCreate` handle the
expected missing reads until the resource is readable. A 404 during that wait is not itself a STOP.
Not documented either way: **ASK** the service to state it, and let the cloud-enabled `basic` test's
create-then-plan prove it against a real workspace. A 404 at that check after a successful wait
(or after successful create when no wait is needed) is a **STOP**. This check does not establish
safe recovery if the wait is interrupted after state was saved.

Check failed-create recovery separately. An idempotent Create can use `retrySafe`; `recoverCreate`
needs a unique bundle-chosen name, GET by that name, and a create timestamp to distinguish the new
object from an unrelated existing one (creator verification is optional). `recoverStampedCreate`
replaces the timestamp check when the create request marks the object as this deploy's; the
README's recovery section gives its conditions. If the API cannot provide these, ask upstream and record a justified `createRecoveryOptOut` entry rather than
retrying an ambiguous non-idempotent create. `create_recovery.go` defines the helper's contract.

### 2.10 Launch stage

**Check.** New fields carry a `stage` in the proto; it reaches `cli.json` as `launch_stage` on the
field and renders as `[Private Preview]` for `PRIVATE_PREVIEW`, `[Public Preview]` for
`PUBLIC_PREVIEW`, or `[Beta]` for `PUBLIC_BETA` in the schema. GA has no tag.
The resource itself has no stage in `cli.json`. Its `x-databricks-launch-stage` in
`bundle/schema/jsonschema.json` comes only from `launchStageOverrides` in
`bundle/internal/annotation/preview.go`, which is a CLI-side decision: PyDABs generates a Python
package for every resource without an entry there, whatever its fields' stages, and skips resources
whose entry is `PRIVATE_PREVIEW` or `PUBLIC_BETA`.

**Verify.** `rg -n launch_stage .codegen/cli.json` around the resource's fields for the field
stages. After `./task generate-schema`, read the resource's entry in `jsonschema.json` for
`x-databricks-launch-stage` and check whether `python/databricks/bundles/<plural>/` was generated.
The Postgres resources are the precedent for an override; every other resource ships without one.

**Verdicts.** This is a CLI decision, not an API ask. The resource is meant to be public in PyDABs
now: **NOTE**, no override. It is not: **NOTE**, add it to `launchStageOverrides` with the stage and
a one-line reason, regenerate, and confirm the Python package is gone. Fields with no `stage` while
the API is in preview: **ASK** for the field annotation so the schema tags them.

The chosen resource stage may match the API's stage: PostgresDataApi is explicitly private
preview because its API is private preview. Keep that override when the resource should stay
out of PyDABs; field labels alone do not prevent package publication. Record the intended bundle
availability and verify the resource-level schema stage and Python registration separately.
Automatic propagation of upstream type stages would require a generator change; it is not the
current contract.

### 2.11 ETag

**Check.** If the resource is edited concurrently by people and automation, it has `string etag`
(AIP-154) and Update honors it.

**Verdicts.** Present, and Update or Delete honor it as a precondition (a mismatch fails with
`ABORTED` or 409): **ASK** the team how the bundle should use it, and write in a comment on
`DoUpdate` which channel detects drift if the adapter does not send it. Present but recomputed by the server on its own
schedule (content migrations, re-keying): **ASK** for a content-stable etag or a documented rule, and
note that the adapter omits it on update. Absent: **NOTE**; drift detection falls back to full read
comparison.

Trace the user-facing conflict policy separately from the Update precondition. For protection
against edits since the last deployment during ordinary deploy, dashboards are the precedent:
`CheckDashboardsModifiedRemotely` compares the persisted and current etags, warns on plan, and
blocks deploy unless `--force` is supplied. Re-planning does not acknowledge the conflict.
`acceptance/bundle/resources/dashboards/detect-change` exercises this flow. A token read during
planning alone protects only the interval from that read to Update; it does not warn about or
prevent overwriting earlier edits.

Trace persistence through successful create/update, `dstate.ExportStateFromData`, state loading,
and bind. Verify the token in the actual plan and outgoing request: the dashboard adapter reads
`config.Etag`, but `cmd/bundle/utils/process.go` calls `statemgmt.Load` only for `InitIDs` or
`ErrorOnEmptyState` consumers. That config-loading path is explicitly unsafe for plan/deploy
because it inserts empty config for deleted resources, so an assignment there does not prove
ordinary planning receives the token. Genie Spaces
persist it for drift detection but omit the precondition because backend migrations change it.
Follow the intended sibling policy, including explicit overwrite handling; do not silently replace
the last deployment's baseline during a GET
or plan. Comparing old and remote etags in `OverrideChangeDesc` is an existing exception to the
usual preference for YAML rules.

A request mock only proves a token is sent. Test an external content edit before planning: plan
warns, ordinary deploy preserves it and fails, re-planning still warns, and explicit `--force`
overwrites it and records a new baseline. Also test edits after a saved plan and its JSON reload
to verify concurrency protection. Read which fields the etag covers; metadata-only updates may
leave a content etag unchanged. Keep any intentional difference from the dashboard policy explicit.

For saved plans, test an edit before saving as well as an edit after saving. Trace the actual
apply path: `--plan` skips `PreDeployChecks`, so a warning emitted while saving does not enforce
refusal when applying. Applying a plan that already contains drift must still require explicit
overwrite consent; the plan's current remote token alone cannot enforce that requirement.
Reproduce the same sequence against the sibling before attributing a failure to the new resource;
dashboards also have gaps in saved-plan conflict checks and token propagation. Report a shared
deployment-engine issue as such, and separate the requested policy from existing behavior.

### 2.12 References from existing resources

**Check.** If an existing bundle resource already carries a field that names this new type (an app
naming its space, a job naming a pool), the two must deploy and destroy in the right order. The
engine orders by `${resources...}` references and `lifecycle.depends_on`; a plain string field
gives it nothing.

**Verdicts.** The referrer's field can hold a `${resources.<plural>.<key>.<field>}` reference and
the API deletes the referenced object only after its referrers are gone: **NOTE**, and add an
acceptance test that deploys and destroys both. The referenced object's delete is refused or races
while referrers exist and nothing signals completion: **ASK** for a completion signal, and record
the destroy race in a comment on `DoDelete`.

### 2.13 Singletons

**Check.** A singleton (one per parent, no id) defines Get and Update only (AIP-156).

**Verdicts.** Clean singleton: **NOTE**. Create means update and Delete means reset; say so in the
adapter's doc comment. Check `apitypes.generated.yml` picked the resource type and pin it in
`apitypes.yml` if it picked a request type.

## 3. What the API linter already covers

"Linter clean" in universe does not mean "ready for DABs". Blocking rule groups include resource Get
and List, output-only resource ids, Create and Update and Delete request shapes, declarative
friendly fields (`name`, `uid`, `display_name`, `create_time`, `update_time`, `delete_time`), and
`OUTPUT_ONLY` on state fields. Not blocking, so check them yourself: field behavior on every field
(2.3 to 2.5), LRO annotations (2.7), etag (2.11), singleton method rules (2.13). Every
`method_exception`, `message_exception` or `field_exception` in the proto is a place to look
twice; exceptions mark exactly the deviations that cost the CLI hand-written code.

## 4. Note to the API team

Draft this when any check is STOP or ASK. Send or file it through an authorized workflow; the
skill itself does not authorize contacting API owners. Keep each item to the field, annotation, and AIP.

```
Subject: <service> API readiness for bundle support (<resource>)

We checked <resource> against what the bundle deployment engine derives from proto annotations.
The items below need an API change; the CLI does not work around them.

1. Identity (AIP-122, AIP-203): <resource> has no single identifier returned on GET. Add `name`
   marked IDENTIFIER, or add `<resource>_id` to Create (AIP-133).
2. Repeated field <field> (AIP-144): elements have a lifecycle but no client-settable key. Add a
   key field on the element, or make the field a list of resource names.
3. Inputs not echoed (AIP-203): <fields> are accepted on Create but not returned by GET. Return
   them, or annotate INPUT_ONLY with the reason.
4. Immutable fields (AIP-203): <fields> cannot change after Create. Annotate IMMUTABLE.
5. Server-computed fields (AIP-203): <fields>. Annotate OUTPUT_ONLY.
6. Update (AIP-134): support update_mask "*", or document the updatable field list.
7. Long-running Create (AIP-151): return the resource id in the operation metadata.
8. Delete (AIP-135): NOT_FOUND unless allow_missing; document async completion.
9. Read after Create: state when GET returns the new resource.
10. Launch stage: set `stage` on new fields. The CLI decides the resource's own stage.
11. ETag (AIP-154): <fields covered, token stability, precondition and overwrite policy>.
12. References: <existing referrers, deploy/destroy ordering, delete completion signal>.

Items marked STOP block the bundle work; items marked ASK can land after the first PR.
```

## 5. Shapes that look unusual but are fine

- A server-assigned id that is stable and returned on GET. Identity is that id.
- A user-chosen id that is `OUTPUT_ONLY` on the resource and supplied as `<resource>_id` on Create.
- Hierarchical names (`parents/{p}/things/{t}`) as long as `name` alone is what GET accepts.
- Singletons with documented update/reset semantics, mapped to the required adapter lifecycle
  methods (check 2.13).
- `IMMUTABLE` deliberately absent on a conditionally immutable field. Check the condition is
  documented instead.
- `OPTIONAL` where you expected `INPUT_ONLY`, as long as the field is echoed.
- A repeated field of plain values or settings with no identity when GET preserves order.
  Otherwise apply check 2.2's reference-safe normalization constraints.
- A whole request-only block such as an initial sub-resource spec that is consumed on Create and
  never echoed, annotated `INPUT_ONLY`.
