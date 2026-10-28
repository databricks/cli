# Probing the live API while implementing a direct-engine resource

## Why

When you add a new resource under `bundle/direct/dresources/`, the cheap-to-write code (`DoCreate`, `DoRead`, `DoDelete`, `RemapState`, grants/permissions wiring, drift classification) hides a lot of assumptions about how the *remote* actually behaves. The SDK type doc-comments are usually thin. The OpenAPI spec is generated and rarely captures backend quirks. The ground truth lives in HTTP responses.

**Don't guess. Issue the call against a real workspace and read what comes back.** A handful of one-line probes against `--profile tmp` will surface every assumption your code is about to bake in: what status code missing resources actually return, which `error_code` string the SDK maps to which sentinel, which `securable_type` the grants API accepts for your resource, whether the API echoes back the field you persist in state, and whether the docs and SDK constants agree on a name.

This skill collects the interrogations that matter and the form in which to do them. Run them *before* you finalize the resource impl, not after a reviewer asks "are you sure?".

The examples use `--profile tmp`; substitute a profile for a development workspace where you can create and delete resources.

## Required probes

### 1. Missing-resource error matches `apierr.IsMissing`

The direct engine treats `apierr.IsMissing(err)` from `DoRead` as "the resource was deleted remotely" (`bundle/direct/bundle_plan.go`, `bundle/direct/apply.go`), and many `Exists()` helpers in `bundle/config/resources/<resource>.go` use the same check. This only works if the remote returns an error code/status the SDK maps to `ErrNotFound`. Verify it, don't assume it.

```bash
./cli --profile tmp <resource>-<resources> get-<resource> 'definitely.does.not.exist.xyz' --debug 2>&1 | grep -E '< HTTP|error_code'
```

What you want to see in the response:

- Status `404` (mapped directly to `ErrNotFound` by the SDK).
- *Or* an `error_code` (`RESOURCE_DOES_NOT_EXIST`, `NOT_FOUND`, …) that `apierr/error_mapping.go` maps to a sentinel that wraps `ErrNotFound`.

If the remote returns `400`/`INVALID_PARAMETER_VALUE` instead, `apierr.IsMissing` will *not* match: a resource deleted out of band makes `bundle plan` fail instead of planning to create it again, and `Exists()` reports an error instead of "doesn't exist". Fix it before merging.

### 2. Asynchronous lifecycle ⇒ which "ready" / "gone" signal to poll

If `DoCreate`/`DoUpdate`/`DoDelete` are async (the call returns 200 but the resource isn't usable yet), you'll need `WaitAfterCreate` / `WaitAfterUpdate` / `WaitAfterDelete`. The exact shape of the wait depends on the API:

- **Wait on a status field**: trigger the operation, then poll `Get` and check the relevant `status.state` / `status.ready` / `status.message` field.
- **Wait on 404**: for delete, poll `Get` until it's gone.
- **Block on the same name**: try a follow-up `Create` with the same name; if it errors with `pending deletion` you need a wait.

```bash
./cli --profile tmp <resource>-<resources> delete-<resource> 'main.test_<unique>' --debug 2>&1 | tail -5
# ...immediately:
./cli --profile tmp <resource>-<resources> get-<resource>  'main.test_<unique>' --debug 2>&1 | grep -E '< HTTP|error_code|status'
./cli --profile tmp <resource>-<resources> create-<resource> 'main.test_<unique>' ... --debug 2>&1 | grep -E '< HTTP|error_code'
```

Read the body the API gives you for "still in progress" — that string is the same one users will see if you skip the wait.

### 3. Which fields the API echoes back

Build a state struct (`*XyzState`) that matches what `Get` actually returns; otherwise drift detection invents diffs. Probe it:

```bash
./cli --profile tmp <resource>-<resources> create-<resource> ... | jq .
./cli --profile tmp <resource>-<resources> get-<resource>    ... | jq .
```

Diff the JSON. Anything you sent on `Create` but the API doesn't return on `Get` is an `input_only` candidate for `ignore_remote_changes` in `configs/<resource_type>.yml`. Anything the API fills in by default belongs in `backend_defaults`. Anything you can't change after create belongs in `recreate_on_changes`. Don't infer — observe.

### 4. Grants / permissions: which `securable_type` (or `request_object_type`) does the API accept?

For UC grants, the SDK exposes an enum of securable types — there is *no* per-resource securable type for most new resources, even when the docs talk about the resource as if it were its own object. To map a resource to grants, find the existing securable type that the API accepts and read its name back:

```bash
# Try the type you suspect:
./cli --profile tmp grants get <suspected_type> '<full_name>' --debug 2>&1 | grep -E 'GET .api|< HTTP|error_code'

# And check the SDK enum for the full set of options:
grep '^const SecurableType' "$(go env GOMODCACHE)"/github.com/databricks/databricks-sdk-go@*/service/catalog/model.go
```

For the generic permissions API (jobs, clusters, model serving, …) the same applies via `request_object_type`: the SDK won't tell you the right value, the API will.

If the response is `200` and `PATCH` on the same path applies your privilege, that securable type is correct. Record the mapping in `grantResourceToSecurableType` in `bundle/direct/dresources/grants.go` (or `permissionResourceToObjectType` in `permissions.go`) with a comment pointing back to the probe — it's the kind of detail reviewers ask about.

### 5. Documentation vs. SDK vs. CLI command name

Names drift between the three. Grep:

```bash
# What does the public docs site call it (plural form, hyphenation)?
# Search docs.databricks.com via WebSearch / WebFetch for the resource name.

# What does the CLI call it?
./cli help | grep -i <resource_keyword>

# What does the SDK call it?
grep -E '^type|^const' "$(go env GOMODCACHE)"/github.com/databricks/databricks-sdk-go@*/service/<service>/model.go | grep -i <resource_keyword>
```

If the docs say "indexes" and the SDK says "Indexes" but you wrote "Indices" in a message, fix the message. The bundle resource key (`vector_search_indexes`, `database_instances`, …) should match the CLI command path and the docs.

## How to surface raw HTTP

Two reliable ways to see exactly what the wire looks like:

```bash
# 1. CLI --debug prints request line, response status, response body.
./cli --profile tmp <subcommand> --debug 2>&1 | tail -25

# 2. The acceptance testserver records every call when RecordRequests=true is in test.toml,
#    then `print_requests.py` formats them. Use that for repeatable assertions on what the
#    impl actually sends, not just what we think it sends.
```

Use `--debug` while exploring against `tmp`; use `RecordRequests=true` once you're locking the behavior into an acceptance test.

## Cleanup

Don't leave probe state lying around. After you confirm a behavior:

```bash
./cli --profile tmp <resource>-<resources> delete-<resource> '<test_name>'
./cli --profile tmp grants update <type> '<full_name>' --json '{"changes":[{"principal":"...","remove":["..."]}]}'
```

If you wrote a small in-bundle reproducer, `bundle destroy --auto-approve` it. Development workspaces are often shared; orphaned indexes/endpoints/etc. show up in other people's tests.

## When to record what you found

If the probe surfaces a non-obvious backend quirk (PATCH-like POST semantics, an `input_only` field, a backend default, an async-deletion window, an undocumented securable type), write the finding into:

- A comment next to the code that depends on it. Reviewers in this repo flag missing comments more often than they flag noisy ones (see `.agents/rules/comments.md`).
- An entry in `bundle/direct/dresources/configs/<resource_type>.yml` with a `reason:` for `recreate_on_changes` / `ignore_remote_changes`, or a `backend_defaults` entry.
- An acceptance test under `acceptance/bundle/resources/<resource>/` that locks the behavior in. The test is the regression guard for the next time the SDK is bumped or the API quietly changes.

## Anti-patterns

- **"The SDK doc-comment says X, so X must be the truth."** It says X because someone wrote a doc-comment from the OpenAPI spec, which says X because someone wrote that, which says X because… The remote is the authority. Probe.
- **Reading the unit-test fixture as a behavior spec.** The fake testserver in `libs/testserver/` is whatever someone wrote to make a test pass; if your new resource needs a behavior the fake doesn't have, the fake is what's wrong, not the real backend. Probe the real backend, then update the fake to match.
- **"It worked in the basic acceptance test."** The basic test exercises the happy path against a fake. Drift, async, error mapping, and grants behavior all live in tests that exist *because someone caught a backend quirk*. Probe before you write the test, not after.
