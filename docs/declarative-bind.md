# Proposal: Declarative target bindings

## Status: Draft

This is a design proposal, not implemented behavior. It preserves the target
configuration proposed in [#4630](https://github.com/databricks/cli/pull/4630)
and builds on the imperative bind plan/apply work in
[#7813](https://github.com/databricks/cli/pull/7813). Neither dependency's
unmerged interfaces are treated as a stable API. Shared no-write planning and
saved-plan origin validation require separate changes covering plans with and
without bindings; this proposal consumes those contracts, not binding-specific
recovery or origin policies. The closed
[#7366](https://github.com/databricks/cli/pull/7366) is historical context,
not the implementation branch for this proposal.

## Problem

`bundle deployment bind` adopts an existing resource, but requires a separate
command for each deployment target. A bundle should be able to describe that
initial ownership decision and preview it together with the deployment changes.
It must not create a resource when the requested object is missing, silently
take over another managed key, or change state before the applicable approval.

The goal is declarative adoption through normal deployment planning, not a
second deployment engine or permanent ID pinning. Configuration generation,
cross-bundle ownership discovery and changes to user authentication are outside
this proposal.

## Configuration and resolution

Use #4630's target-only shape. The binding key names a resource declared in the
bundle's selected configuration:

```yaml
variables:
  existing_job_name:
    default: shared-ingestion
  existing_job_id:
    lookup:
      job: ${var.existing_job_name}

resources:
  jobs:
    ingestion:
      name: shared-ingestion

targets:
  prod:
    bind:
      jobs:
        ingestion:
          id: ${var.existing_job_id}
```

A quoted literal such as `id: "12345"` or a variable supplied with `--var` is
also valid. This does not add root-level `bind` or revive
`resources.<type>.<key>.lifecycle.bind` from #7366.

During target selection, carry the selected bindings into the active dynamic
configuration before normal variable/lookup resolution. Use the same variable
precedence, target overrides, source locations and diagnostics as resource
configuration. Do not later read an unresolved copy from `b.Target.Bind`.
Bindings belonging to unselected targets are not consumed. IDs must resolve to
nonempty strings before planning; deployment-time resource-output references
and unresolved values fail with the binding's configuration path and location.

This requires a new internal selected-target projection: main's
`MergeTargetOverrides` does not merge bindings, and the resolution mutators
operate on `b.Config`. The internal representation must not expose an additional
user-facing root field through loading, generated schema or Python types.

Only configured public top-level resources supported by the shared binding
path are valid targets. Unknown types/keys, internal resources, and independent
permission/grant child bindings are errors. Children remain managed through
their parent's normal deployment. Reuse resource resolution and adapter
registration rather than maintaining a separate list of bindable types.

## Identity and lifetime

Compare ownership using `(canonical resource type, normalized ID)`, not the
raw ID string alone. Check both the selected declarations and all managed keys
in the authoritative deployment state. Two keys cannot manage the same typed
identity. Equal text in unrelated resource types is not inherently a conflict.
The documented exception is `genie_spaces`/`genie_agents`: both address the
same backend object, and dual ownership remains unsupported.

Normalization follows the resource's actual identity semantics:

| Identity | Existing behavior to reuse | Do not assume |
| --- | --- | --- |
| Job ID | Decimal parsing in `parseJobID`; decimal formatting on create | Different numeric spellings are distinct objects |
| Pipeline ID | Pipeline adapter reads by `PipelineId` | Arbitrary UUID spellings or case folding are accepted |
| UC full name | Resource-specific `IDFromState` and API reads | Universal case folding, quote removal or dot splitting |
| API resource name/composite ID | Resource-specific prefix extraction and parsers, such as `ParseDataQualityMonitorID` | Endpoint URLs, names and API paths are interchangeable |

There is no universal input-normalization helper today: `Exists` returns only
existence/error, and optional `IDFromState` serves field-derived identities.
Any missing normalization belongs at the shared resource-adapter boundary,
reusing those parsers and response identity extraction. It is a proposed seam,
not a new binding-specific registry or permission to guess API equivalence.

These outcomes assume normal configuration resolution has succeeded:

| State before deploy | Binding declaration | Result |
| --- | --- | --- |
| Key unmanaged | Existing ID | Adopt, then reconcile through the normal plan |
| Key unmanaged | Missing object or failed read | Error; no create fallback or adoption record |
| Key managed | Same typed identity | Ordinary deploy, not a second bind |
| Key managed | Different typed identity | Error naming both IDs and requiring explicit ownership transfer through supported bind/unbind operations |
| Key managed | Declaration removed | Ordinary deploy; omission does not unbind |

Lookup variables keep their normal eager resolution. Every configured lookup
without an explicit value is resolved during initialization, even when no
binding references it or its resource key is already managed. A retained name
lookup is not a durable adoption token: renaming or deleting the remote job in
the example can make later commands fail before planning. Removing only the
`bind` entry does not remove that lookup.

After adoption, remove the completed binding and any now-unused lookup
variables. Alternatively, replace the lookup with the captured literal ID or
supply that ID as an explicit variable value, such as
`--var existing_job_id=12345`. This proposal does not add managed-key lazy
lookup resolution. Normal configuration resolution remains a prerequisite for
deploy, destroy and unbind; those commands do not bypass a stale lookup.

Adoption is not an immutable-ID lifecycle policy. On later same-ID deploys,
normal rename/recreate rules and `prevent_destroy` still apply. For example, a
UC schema rename changes its full-name deployment ID from `main.old_name` to
`main.new_name` while retaining the backend's internal `schema_id`. Preserve
the normal non-destructive rename UX. Retaining `id: main.old_name` makes the
next deploy fail the ownership check. Remove the completed adoption declaration,
or update it to the newly managed identity. Do not silently reinterpret it as
permission to switch back. This consequence needs explicit review; retaining
#7366's permanent pin guard would be a different contract. A job update is not
this example: it resets the existing job without changing its ID.

`bundle deployment unbind` is the explicit state-only ownership operation.
Explain that a retained declaration will adopt again on the next deploy. A
different declared identity requires explicit unbind/bind, not an automatic
detach, but that path must support the deployment's actual state backend.

DMS-authoritative ownership operations are a prerequisite, not existing support.
Today's `DeploymentBundle.Bind` and `Unbind` open `ReadingFile` state, which
rejects a persisted `FeatureDeploymentHistory` marker with
`ErrUnsettingRecording`. Require the shared bind/unbind path to read actual DMS
ownership and update it through normal service recording/finalization under
the deployment lock, preserving the recording marker and consistent child
ownership without deleting the remote resource. Do not enable declarative
adoption for DMS-authoritative deployments before that prerequisite is met or
direct users to an unsupported escape path. Disabling recording, deleting state
or destroying resources is not a recovery alternative. File-authoritative
shadow history is a different mode; its existing bind/unbind support does not
establish this prerequisite.

After successful configuration resolution, `bundle destroy` never adopts and
continues to destroy managed resources according to normal lifecycle rules,
even if a declaration remains. State migration likewise must not cause adoption.

## One authoritative preview

1. Resolve configuration, resource keys and typed identities. Load a snapshot
   from the actual state source, including Deployment Metadata Service (DMS)
   resources when enabled. A missing local state file does not prove an object
   is unmanaged when DMS is authoritative.
2. Include pending WAL recovery through the common read-only planning contract
   below, without persisting recovery to authoritative state, deleting WAL,
   writing corruption side files, or creating DMS deployment/history versions.
   Its corruption policy applies equally with and without bindings; adoption
   does not choose a second recovery policy.
3. Stage all new adoption records in that snapshot using the shared bind
   plan/apply logic. Then calculate the ordinary deploy plan against the staged
   state. This lets dependencies and bound-parent outputs resolve together,
   rather than binding one resource into real state before planning the next.
4. Present the complete adoption and deploy result. Every newly adopted
   key/type/ID is visible, including a pure state-only adoption. Ordinary
   state-only entries are currently hidden in text/counts; that must not hide
   the ownership change. JSON and saved plans retain the same information.
5. Apply the established confirmation policy once for the combined result,
   before authoritative resource/state/WAL changes. `--auto-approve` honors
   that boundary; it does not bypass validation or `prevent_destroy`.

The proposed confirmation policy preserves the existing prompting distinction;
the complete adoption preview is new output:

| Combined result | Confirmation |
| --- | --- |
| Pure adoption with no subsequent resource changes, including bundle annotations | New visible adoption preview, no prompt |
| First adoption whose subsequent deploy changes that resource, including metadata-only changes | Binding confirmation, covering the full combined plan |
| Ordinary destructive actions | Normal destructive-action confirmation, combined with binding confirmation if needed |
| Same-ID ordinary non-destructive updates; no new adoption drift | No additional binding prompt |

Current no-drift imperative bind has neither a preview nor a prompt:
`phases.Bind` prints changes only when `result.HasChanges && !opts.AutoApprove`.
Only its no-prompt policy is preserved for pure adoption, not its silent output.

Bundle-owned metadata is not exempt from adoption drift. Job initialization
sets `deployment`, `edit_mode` and `format`; UI editing is normally locked,
except in a DBR workspace with experimental YAML sync enabled in development
mode. When the example adopts a job created outside a bundle, it normally
plans at least a metadata/UI-lock update, so binding confirmation is intended.
A noninteractive deployment then requires `--auto-approve`. The no-prompt row
applies only when the complete subsequent plan has zero resource changes,
including annotations, not merely when the user-authored settings match.

A declined or unsupported required prompt leaves authoritative resource state,
WAL and DMS versions unchanged. It must not report successful adoption. Existing
user hooks, builds, file synchronization and artifact uploads are not made
transactional by this design; the guarantee here covers binding/resource
operations and authoritative deployment state. The preview must not claim that
those other deploy activities have no effects.

### Shared state/recovery prerequisite

Current recovery is not specific to binding. `ProcessBundleRet`'s non-DMS path
calls `StateDB.Open(..., ReadingFile, WithRecovery(true), ...)` before planning.
`DeploymentState.replayWAL` already saves recovered state and removes WAL there,
including stale WAL cleanup; `mergeWalIntoState` skips malformed entry lines
and saves them to `.wal.corrupted`. Valid replay records work an earlier approved
deploy already performed; it is not a new unapproved resource operation. A lost
Create record can cause duplicate creation on an ordinary deploy too.

Unchanged persistent recovery nevertheless cannot meet this proposal's no-write
planning/rejection contract. Establish that contract in a separate shared
plan/deploy change before integrating declarative adoption. It must use the same
read-only state selection and recovery for binding-free and binding-bearing
plans, live deploys and saved-plan applies. Bindings, their selection and their
presence in a saved envelope must not select the state-read mode.

The shared change must separate selection/replay from persistence, reusing the
existing source selection, valid entry order and header/lineage/serial/feature
rules. Select state after `phases.Initialize` but before the first pull/open can
write it: `PullResourcesState` can overwrite the original local file with a newer
remote winner, and changing only the later `OpenDirectStateForRead` is too late.
Keep pending recovery in the detached planning result and retain originals until
the shared approved apply/recovery transition. Apply the same contract to later
readers; `OpenWithData` alone is not authoritative source selection or WAL replay.

The proposed uniform policy rejects unreadable state or corrupt recovery records
before planning/adoption. A skipped entry cannot establish ownership. This changes
ordinary plan/deploy recovery too and requires explicit shared-owner review,
including how users inspect/repair corrupt state. It is not a second parser or a
binding-only fail-closed option. Do not enable this integration before that common
policy is settled; retaining persistent recovery would require an explicit change
to the no-write contract, not a silent exception for binding-free deployments.

Read DMS resources from the actual authoritative deployment/version without its
writable finalizer, which can persist a local tombstone even without resource
writes. A temporary local file is not a substitute for DMS authority. The common
read path applies even if live declarations were removed after saving a plan, so
there is no need to decode a binding envelope early just to choose recovery.
Strict saved-plan decoding and origin/state validation must still finish before
entering writable mode, with state revalidated under the apply lock. These shared
APIs and policies are prerequisites, not existing behavior or changes made here.

## Apply and recovery

Under the normal deployment lock, refresh the authoritative snapshot and
revalidate the plan's origin, state features, lineage, serial, DMS version and
pending-recovery identity before entering writable mode. A changed binding,
lost state file or concurrent recovery requires replanning, not overwriting.
An initial validation before a prompt does not replace this apply-time check.
Re-read first-adoption targets by their captured IDs, not by repeating lookups.
Missing/forbidden targets or changed identity fail before adoption is recorded;
use resource-specific etag/precondition checks for the approved remote baseline.
If changed remote data invalidates the preview, require a new plan rather than
silently applying a different adoption. This is not a cross-API transaction.

Compose the adoption records and ordinary resource actions through the shared
plan/apply/WAL machinery. #7813's private `calculateBindPlan`, `applyBindPlan`
and `FinalizeBind` are single-resource imperative work, not an existing
multi-resource/deploy API. The proposed composition must preserve the original
snapshot's stale guards across its internal adoption/deploy transition; it
cannot validate a second plan against a serial it has already invalidated.

Record adoption before actions that need the newly managed identity, without
backend mutation for the adoption itself. Use canonical `RecordState`/
`saveState`, including internal-ID recording, compaction and sensitive-field
scrubbing; preserve remote etags and unresolved dependency handling. Permission
and grant changes belong in the ordinary deploy plan, not a hidden bind phase.

Use normal partial-progress finalization and recovery if later actions fail.
Already completed adoptions remain recorded; retry treats matching identities
as managed and plans only remaining work. Do not implement a separate rollback,
promise all-or-nothing backend deployment, or restore an old state over
successful operations. No stale-plan failure may write an adoption record.

`--select` limits adoption and deployment to the normal selected dependency
closure. It must not bind unrelated declarations as a side effect. Ownership
conflicts against unselected managed keys still fail; selection cannot authorize
two keys to own the same object.

## Shared saved-plan origin prerequisite

Origin validation is a separate all-plan change, not part of a binding envelope.
Every newly written plan, with or without bindings, must carry the same origin
metadata and pass the same shared apply-time guards:

- Selected target and resolved workspace host/routing identity, including string
  workspace/connection IDs and account routing when configured. Reuse the existing
  host-query extraction and configured workspace identity.
- Canonical remote state location and actual state backend; DMS deployment and
  version identity when present, including a first-deploy origin before an ID
  exists. A profile name or local checkout path is not that identity.
- Existing state features, lineage and serial, plus the snapshot/recovery token
  needed to reject a changed pending WAL or authoritative DMS version.

`ValidatePlanAgainstState` already checks features/lineage/serial. Extend the
shared guards rather than replacing them. Two empty first-deploy lineages are
not sufficient: a plan for one empty target/workspace/state location must be
rejected by another, whether or not either has bindings. Allow a fresh checkout
of the same origin, and revalidate under lock after any prompt. Do not reconstruct
missing origin metadata from the apply command's configuration.

Avoid a second identity probe. `auth.ResolveWorkspaceID` uses configured string
IDs first, but otherwise calls `/Me` through `CurrentWorkspaceID`.
`PopulateCurrentUser` already obtains and caches the current user through `/Me`;
that cached user does not itself retain the response's workspace routing header.
The shared initialization/origin change must capture and reuse that response
identity or cache the resolved workspace context for the command. It must not
call an uncached resolver after initialization and add another `/Me` request.
Configured identity and the `none` sentinel keep their existing semantics; a user
ID, profile name or local path is not a substitute for workspace identity.

The shared origin change also owns the explicit compatibility decision for
origin-free legacy v2 plans. Those bytes cannot prove origin; do not claim they
pass the new guards or silently infer the missing data. Requiring regeneration
would change legacy apply behavior and needs maintainer agreement and tests in
that separate change. Binding-free v2 format/loading support is not removed by
this binding proposal, and an unconditional v3 bump is not a substitute for
settling that policy. Do not integrate adoption until the common origin contract
and its legacy-plan policy are approved and available.

## Saved binding intent

Persist the resolved typed binding intent and adoption records alongside the
ordinary plan and its shared origin metadata. Record each key, canonical type,
resolved ID and whether first adoption was planned. A saved plan must not repeat
a name lookup and silently select a different object at apply.

Add a typed top-level binding envelope containing only that intent and adoption
records, not a second origin representation. Serialize it whenever declarative
intent is selected, including already-managed declarations and pure adoption;
omit it only for binding-free plans. Applying with selected declarations but
missing/incomplete binding metadata fails rather than reconstructing adoption
from configuration.

Main's `currentPlanVersion` is 2, and `LoadPlanFromFile` already calls
`DisallowUnknownFields`. Existing readers therefore reject a new binding
envelope instead of ignoring its semantics. Keep this strict check and version
2 for this additive binding format, preserving binding-free v2 loading. The
separate all-plan origin change must test and document its own legacy apply
policy. Recheck the shared format and loader at implementation time: any
semantic change an older reader would accept requires the actual version guard
to advance. Optional JSON fields are safe here only because the verified decoder
rejects unknown structured fields and the new validator requires complete binding
metadata when applicable.
Applying uses captured intent and normal saved-plan policy, not newly edited
binding configuration; changed declarations require replanning.

## Acceptance and failure cases

Implement these as acceptance tests using the stateful test server and existing
helpers. Cover the applicable DMS/history and `READPLAN` matrices; pure identity
and format guards also warrant focused unit tests. Shared recovery/origin cases
belong in their separate prerequisite changes. Uniform corruption rejection
below is a proposed acceptance requirement pending shared-owner agreement, not
an existing or approved recovery policy.

| Case | Required evidence |
| --- | --- |
| Literal, variable override, lookup, selected/unselected targets | Correct resolved ID and source diagnostics; no detached raw-target values |
| First adoption, repeat deploy, omitted declaration | Existing object remains managed; no duplicate create; omission does not unbind |
| Retained name lookup after remote rename/deletion; binding removed alone | Normal eager-resolution failure before planning, including an unused lookup; no managed-key bypass |
| Completed binding and unused lookup removed; lookup replaced/explicitly overridden | Deploy, destroy and unbind pass configuration resolution and retain their normal ownership/lifecycle behavior |
| Same-ID update, changed-ID declaration, UC schema full-name rename | Normal update/rename UX; retained old-name declaration fails the next deploy; cleanup/new managed identity succeeds |
| Numeric spelling, UC/composite IDs, Genie dual surface | Typed duplicates fail across keys; unrelated equal strings do not; no speculative normalization |
| Missing/forbidden/malformed ID, unknown key/type, child binding | Actionable error, no create fallback or state/WAL/DMS mutation; include deletion or lost access after preview |
| Multiple adoptions and bound-parent outputs | Correct combined plan, dependencies, child identities and resulting API references |
| `--select` with adopted and unselected resources | Only selected closure changes; existing ownership conflicts still detected |
| Plan, no-drift adoption, drift, decline, noninteractive, auto-approve | Complete preview and exact prompt policy; decline/rejection leaves authoritative files/WAL/resources/DMS versions unchanged |
| Metadata-only initial job adoption; genuinely zero-change adoption | Metadata/UI-lock changes require binding confirmation or noninteractive `--auto-approve`; decline leaves ownership unchanged; only zero-change adoption has no prompt |
| Valid pending WAL, DMS without local state, with and without bindings | Shared snapshot recovery only; no cleanup/version writes during preview; authoritative ownership preserved |
| Corrupt WAL with a lost Create/ownership record, with and without bindings | The separate common policy rejects planning without adoption or state/WAL/side-file/DMS writes; adding or removing bindings never selects tolerant versus fail-closed recovery |
| Earliest plan/deploy state pull/open, with and without bindings and with bindings outside `--select` | The shared read path selects a newer remote state and valid/corrupt/stale WAL before materialization/recovery can overwrite original state/WAL; originals remain unchanged on preview or rejection |
| Live plan versus saved plan from a fresh checkout | Identical resolved adoption/actions; no lookup retargeting during apply |
| Binding-bearing saved plan with live declarations removed | Common read-only recovery does not depend on live intent or early envelope decoding; strict decoding and shared origin/state guards reject stale or wrong-origin apply without writes |
| Changed features/lineage/serial/WAL/DMS version | Stale rejection before adoption or resource writes, including a race while prompting |
| Wrong target/workspace/state path on first deploy, with and without bindings | The separate all-plan origin guard rejects even when both lineages are empty; include same host with different workspace routing |
| Initialized/configured workspace identity, with and without bindings | Origin acquisition reuses/caches the command's identity context and adds no redundant `/Me` probe |
| Missing binding metadata, old reader and binding-free v2 plan | Missing required binding metadata fails; old strict reader rejects the new binding envelope; binding-free v2 loading is preserved and legacy origin-free apply follows the separately approved common policy |
| Sensitive fields, internal IDs, etags and partial failure | Canonical sanitized durable state; normal retry/recovery, no duplicate adoption |
| Destroy, migration and imperative bind/unbind | No implicit adoption; explicit ownership operations and notices remain usable |
| DMS-authoritative changed ID and explicit unbind/bind, without a local resource snapshot | Changed-ID rejection preserves ownership; the shared prerequisite transfers ownership and children through the correct DMS versions without backend deletion or disabling recording |

Coverage requiring actual APIs belongs in acceptance tests with `Cloud = true`,
which also run locally. Verify representative job, pipeline and UC adoption by
reading their real IDs/configuration and durable state after deploy, retry,
saved-plan apply and declaration removal. Historical green reports on #7366 or
imperative-only tests do not establish declarative correctness.

## Integration and review decisions

This document changes no runtime or schema. Keep #4630's configuration ownership
and #7813's shared imperative foundation; align the missing selected-target,
identity, DMS-authoritative ownership operations, composition and saved binding
intent before implementing a residual adapter. Shared no-write state/recovery
and all-plan origin validation must be separate reviewed prerequisites, covering
binding-free and binding-bearing plans identically. Their owners must settle
uniform corruption handling, workspace-context reuse and legacy origin-free v2
apply policy; this design neither allocates that work nor changes those policies.
Do not fork either proposal into a competing generic engine. Recheck main and
both dependencies at their actual merged SHAs.

Maintainer review is requested on adoption rather than permanent pinning
(including the later-replacement example), the combined confirmation threshold,
and ownership/policy agreement for those shared prerequisites. Merge of this
design is not delivery of declarative binding. Runtime implementation, generated
schema/Python parity, local/cloud tests, CI, implementation review and post-merge
validation remain separate gates.

## Source snapshot

Main inspected on December 8, 2026:
[`d8f7df8453ac7903bd7df54ab6ddccef1a9c1c95`](https://github.com/databricks/cli/tree/d8f7df8453ac7903bd7df54ab6ddccef1a9c1c95).
Relevant paths are `bundle/config/mutator/select_target.go`,
`bundle/config/mutator/resolve_lookup_variables.go`, `bundle/config/root.go`,
`bundle/phases/initialize.go`, `bundle/deploy/metadata/annotate_jobs.go`,
`bundle/config/resources.go`, `bundle/direct/dresources/adapter.go`,
`bundle/direct/dresources/genie_agent.go`, `bundle/direct/dresources/job.go`,
`bundle/direct/dresources/schema.go`, `cmd/bundle/utils/process.go`,
`cmd/bundle/utils/destroy.go`, `cmd/bundle/deployment/unbind.go`,
`bundle/direct/bind.go`, `bundle/direct/dstate/state.go`, `bundle/phases/bind.go`,
`bundle/phases/deploy.go`, `bundle/direct/apply.go`,
`bundle/direct/bundle_plan.go`, `bundle/deployplan/plan.go`,
`bundle/statemgmt/state_pull.go`, and
`libs/auth/workspace_id.go`.

State-opening, target-initialization and imperative ownership paths were
rechecked at main
[`2bc01d86f9aac3f7bc386a8dc773d3d9c62ecec0`](https://github.com/databricks/cli/tree/2bc01d86f9aac3f7bc386a8dc773d3d9c62ecec0).
The common state/recovery, saved-plan and workspace identity callers were
rechecked on December 9, 2026 at canonical main
[`9a14b12098274c0932ff89473687fad8eef29394`](https://github.com/databricks/cli/tree/9a14b12098274c0932ff89473687fad8eef29394)
when separating these prerequisites in response to review.

Dependency snapshots, not merged contracts: #4630
[`d30ed6e3ac78e771d981b25f8d5dc3654e7b5e39`](https://github.com/databricks/cli/tree/d30ed6e3ac78e771d981b25f8d5dc3654e7b5e39)
and #7813
[`7bbe69b040381856371105a7fc36e68e0efe1666`](https://github.com/databricks/cli/tree/7bbe69b040381856371105a7fc36e68e0efe1666).
