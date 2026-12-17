# Pitfalls

Patterns that have cost resource PRs weeks of review. Each entry: what it looks like, why it is a
problem, what to do instead. Reviewers use the same list, so finding yourself here before you open
the PR saves a round trip.

## Design

**A list key built from several fields, or from a value that is not a string field.** `KeyedSlices`
returns the name and value of a real string field; the engine later looks elements up by that field.
Non-string fields are skipped by lookup. A key such as
`"member", "a=x|b=y"` pairs elements for the diff but cannot be looked up. Pattern-based rules
such as `recreate_on_changes` still match, but comparisons that need the old or remote value
can fail, including remote-already-set and conditional ignore rules. What to do:
go back to the API readiness gate, section 2.2. The fix is a client-settable key field on the
element, in the API. Not a composite key, not an engine change.
Preserve the existing `MaterializedFeatureMemberKey` and cluster `libraryKey` exceptions described
in the [engine contract](../../../../bundle/direct/dresources/README.md#slice-ordering-keyedslices);
they are not onboarding precedents.

**`OverrideChangeDesc` in a new resource.** Use it as a last resort when YAML cannot express
the needed logic, following the [engine contract](../../../../bundle/direct/dresources/README.md#overridechangedesc).
First check for an API shape or annotation gap, such as the key problem above, an update endpoint
that cannot apply mutable fields, or a rule that belongs in the proto. Raise those upstream before
writing an override. Other behavior can need an override too: `registered_model.go` distinguishes
an omitted aliases section from an explicitly empty one. Explain why YAML cannot express the
behavior and name the replaced rule when one exists. The contract's etag and redacted-input
comparisons are examples of that decision.
Preserve the existing materialization-set override described in the engine contract's
[partial-update](../../../../bundle/direct/dresources/README.md#no-update-or-a-partial-update)
and [keyed-slice](../../../../bundle/direct/dresources/README.md#slice-ordering-keyedslices) sections.

**`DoUpdate` that promises more than the API supports.** A partial update is valid when every
other field is classified as immutable and the adapter sends the documented static mask:
`feature.go` updates only the description. Ask upstream for missing `IMMUTABLE` annotations and
use commented YAML bridges until they land. If there is no usable update, or membership can only
be removed, omit `DoUpdate` and recreate on changes; stop if recreation is unacceptable. Do not
decide which changes are updatable in Go for a new resource. Preserve the existing
[`materialization_set` exception](../../../../bundle/direct/dresources/README.md#no-update-or-a-partial-update);
follow readiness check 2.6 for a new resource with the same endpoint shape.

**Hand-written rules that mirror annotations.** `recreate_on_changes` for a field the proto should
mark `IMMUTABLE`; `ignore_remote_changes` for a field that should be `OUTPUT_ONLY` or `INPUT_ONLY`.
Acceptable only as a bridge: one comment per rule naming the API behavior, and the proto change
filed before the PR opens.

**A mirror config struct instead of embedding the SDK type.** The bundle schema follows the API.
Embed the SDK resource type in the config type; add a wrapper only when the SDK hides identity
behind `json:"-"` fields, and keep the wrapper to identity plus the embedded body.

**Convenience syntax in the resource.** Friendlier duration units, shorthand that expands one config
entry into several API objects, defaults the API does not have. These are bundle-wide features that
belong in the config phase for every resource, in their own PR, after a design discussion. The
resource PR speaks the API's language. The one exception is a file reference for a payload the
server re-serializes, which the readiness gate (check 2.3) treats as part of drift detection.

## Adapter

**Waiting inline in `DoCreate` when the id is already known.** State is persisted after `DoCreate`
returns; a poll loop inside it means an interrupted deploy leaves an untracked resource. Return the
id and poll in `WaitAfterCreate`. If the API only yields the id at completion, say so in a comment
and in the API readiness note.

**Prefixing errors with the resource or id.** The engine already prints `cannot create
resources.<plural>.<key>: ...` and `updating id=...`. A second prefix repeats the same id twice in
one line. Return SDK errors as they are.

**Checking what the framework guarantees.** Receivers, the arguments to `DoCreate`, `DoUpdate` and
`DoDelete`, and the id passed in are never nil or empty; a check "just in case" is dead code. The
framework also rejects an empty id returned by `DoCreate` or `DoUpdateWithID` before saving state.
Take the id from the response or operation metadata, or return the stable client-chosen identity
when Create returns no body, as secret scopes do. Repeat the check in the adapter only if a more
specific error would add useful context.

**Logic in `RemapState`.** It is a field-by-field copy. Remapping a differently named field there
hides real drift. Put the remap in `DoRead` and make the field part of the remote type.

**A custom update mask in a new resource.** Send `*` when the API supports it, otherwise an
accepted static list with a comment. Do not derive the mask from the planned changes. If neither
works with the actual request body, follow readiness check 2.6's upstream ask. Preserve the existing
[Postgres mask exception](../../../../bundle/direct/dresources/README.md#update-mask) during
maintenance. Acceptance of `*` does not prove omitted fields are cleared; verify merge behavior and
explicit clearing as readiness check 2.6 requires.

## Fake server

**Duplicating service policy without a CLI test that needs it.** Model input validation and error
contracts the CLI tests rely on in the stateful handler, including missing-parent and duplicate
errors. Avoid adding unrelated field-combination, cascade, or error-aggregation policy solely to
duplicate service tests. Verify additional service-policy behavior against server source or a
cloud test; the testing rule still requires necessary local handler contracts.

**Failure triggered by a magic string in a fixture.** A feature name containing `fails` that makes
the fake return an error is invisible to the next reader. Use `fault.py` and `kill_after.py`.

**Operations that are always already complete.** If the API is asynchronous, the fake should be
able to return a pending operation at least once, or the polling loop is never exercised locally.

**Plain-text error bodies.** Use JSON with the appropriate `error_code` to preserve the API's
specific error contract; arbitrary plain text can map to the wrong typed error.

## Tests

**An invariant config that is not in the matrix.** Adding the template is half the step. Register it
under `EnvMatrix.INPUT_CONFIG`, exclude the legs it cannot run, and prove it ran.

**Many directories, one behavior each.** More than five directories under `resources/<plural>/`
usually means backend refusal cases got their own tests. The canonical set is `basic` (with `Cloud = true`),
`remote-delete`, plus one directory per plan behavior the resource adds (an immutable field, a
dependency). Check that each covers a distinct CLI behavior; fold cases already covered elsewhere.

**Plan-only coverage of a recreate.** `bundle plan` showing `recreate` proves the classifier; only
`bundle deploy --auto-approve` proves the delete and create requests. Execute it.

**Dumping an API response into the golden.** The backend adds fields; the golden breaks. Project to
the fields you assert.

**Titles as paragraphs.** `title` takes one line. Explanation belongs in a code comment, not in
`output.txt`.

**Goldens with unresolved `${resources...}` references.** The script printed config, not state.
Print what the deploy produced.

**A `[[Server]]` stub for a route the fake models.** Stubs are for routes the fake does not have.
Teach the fake instead.

## Wiring

**Approval prompt checked only for deploy.** Use `approvalTable` in `bundle/phases/approval.go`.
Supply both messages, or document why destroy has a separate prompt or needs none, following the
existing exceptions. `TestApprovalTableEntries` checks those entries.

**A type missing from the deployment-history allowlist, silently.** Either add it (and coordinate
the backend allowlist) or exclude the `DMS=true` leg with a comment. Never leave the leg failing or
unexplained.

**The bind test in the resource directory.** It lives under `acceptance/bundle/deployment/bind/`.

**Placeholder descriptions left in `annotations.yml`.** Fill the resource-level and field
descriptions, then regenerate the schema; do not edit `jsonschema.json` by hand.

## Scope and prose

**Changes to another resource riding along.** Approval prompts for a related type, a mutator
tweak, a message rewording. Each is its own PR.

**Comments that explain the engine.** A comment on the adapter should say what the API does that
the code is reacting to. How the planner matches patterns, or what `ignore_remote_changes` means,
belongs in the engine's README, once.

**Copying a mechanism without checking existing helpers.** Matching an exemplar does not exempt a
block from review. Search neighboring code and shared helpers before duplicating UC-name parsing,
setup, or request handling. Reuse an applicable helper; explain a different shape through its
behavior. A small helper related to the resource can close a concrete consistency or maintenance
problem, while an unrelated extraction belongs in a separate PR. Repetition alone is not a bug.
The per-resource `<resource>_fields()` helper in the directory's `script.prepare` is required when
printing an API GET response; add it when no suitable helper exists. It projects asserted fields
under `.agents/rules/testing.md` and is not an extraction solely to remove repetition.

**PR descriptions that carry what the code should.** Decisions, API requests and test runs belong
in the code: a comment on the rule or mask, the test list entry, `Cloud = true` in `test.toml`. The
description says what the resource is and the shape of its identity and update, in a few
sentences, and stops.
