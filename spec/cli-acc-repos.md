# Stop CLI tests from leaking Git folders in the test workspace

## Problem

As of 2026-10-09, the AWS CLI test workspace (deco env `aws-cli`) held ~34,090 workspace objects under the CI service principal's `/Repos/<sp>/` folder. They are 68 Git folder checkouts that integration and acceptance tests created and never deleted:

| Name pattern | Repos | Objects | Created by |
|---|---:|---:|---|
| `integration-test-<hex>` | 31 | 23,478 | `TemporaryRepo` in `integration/internal/acc/fixtures.go` (clones `databricks/cli`), e.g. via `integration/python/python_tasks_test.go` |
| `test-repo-ci<RUNID>x<suffix>` | 9 | 8,269 | `acceptance/workspace/repos/*/script` and `acceptance/bundle/debug/fetch-repository-info/script` (clone `databricks/bundle-examples`) |
| `empty-repo-sync-integration-<hex>` | 25 | 729 | `setupRepo` in `integration/cmd/sync/sync_test.go` |
| other, incl. `probe-<hex>` | 3 | 1,614 | unknown |

No single repo is large; the volume is ~40 full checkouts of large repos (~780–924 files each).

### Why they leak

- Go tests delete their repo in `t.Cleanup`, which `go test` skips on abnormal termination: a `-timeout` kill, a panic, or a cancelled CI job. The isolated PR workflow (`cli-isolated-pr.yml` in eng-dev-ecosystem) sets `concurrency: cancel-in-progress: true`, so a new push to a PR cancels the running tests and orphans every repo created so far. A failed `Repos.Create` leaves nothing behind, so that is not the cause.
- Acceptance tests: the harness (`readMergedScriptContents` in `acceptance/acceptance_test.go`) appended `script.cleanup` after the main script, so cleanups did not run when the script failed. Several repos scripts registered `trap cleanup EXIT` only after creating the repo, or had no cleanup at all.

### Why the reaper doesn't remove them

The deco reaper (`deco env cleanup`, in eng-dev-ecosystem) only sweeps `/Users`. It treats `/Repos` as a system directory that it never removes.

Separately, the weekly env-cleanup workflow had failed every run since ~2026-08-15 with `default auth: cannot configure default credentials` (missing Azure login steps). Until that is fixed it doesn't sweep `/Users` either, which the fix below relies on.

### Tracing a leaked folder to a CI run

`ci<RUNID>x` embeds the GitHub Actions run ID of the eng-dev-ecosystem workflow that ran the tests (`cli-isolated-pr.yml`). That run's `pull_request_number` input is the `databricks/cli` PR under test. With an account that can read eng-dev-ecosystem:

```sh
gh api repos/databricks-eng/eng-dev-ecosystem/actions/runs/<RUNID> --jq '{created_at,display_title,event,html_url}'
```

The random-hex names carry no run ID and can't be traced.

To recount objects per repo: list `/Repos/<sp>/`, then recursively list each child with `databricks --profile aws-cli workspace list <path> --output json` and sum the entries per child. 24 parallel workers took 1–2 minutes for the ~34k objects.

## Tasks

1. **Mitigation:** delete the 68 leftover repos.
   - Get a profile with `deco env save -n aws-cli --isolated`. Without `--isolated`, deco looks up a Key Vault that doesn't exist.
   - List them with `databricks --profile aws-cli workspace list /Repos/<sp> --output json` and delete each with `databricks --profile aws-cli repos delete <id-or-path>`.
   - They are abandoned CI checkouts owned by the test service principal, but the workspace is a live CI target: delete in batches and recount. `workspace delete` is permanent (no Trash).
2. **Fixes in this repo:**
   1. Delete repos even when a test fails: `TemporaryRepo`, `setupRepo`, the acceptance repos scripts (register the trap before creating), and cleanup-on-failure in the acceptance harness.
   2. Create test Git folders under the service principal's home (`/Users/<sp>/...`), which the reaper sweeps, instead of `/Repos`. Git folders outside `/Repos` are supported.
   3. Add a backstop sweep keyed on the run's `ci<RUNID>x` prefix.
3. **Fixes in eng-dev-ecosystem:**
   - Extend the reaper to `/Repos/<sp>/`. There may be reasons not to blanket-delete `/Repos` elsewhere, so do this in addition to 2.2.
   - Fix the weekly cleanup workflow's auth.

## Status on this branch

Done: task 2.1 and the repo side of 2.2.

- f27c8509d: `TemporaryRepo` and `setupRepo` create under `/Users/<me>/`, and name the repo `ci<RUNID>x...` when `GITHUB_RUN_ID` is set.
- e6bad49c0, 0933860e7: the acceptance repos scripts create under `/Users` and register `trap cleanup EXIT` before `repos create`; outputs regenerated.
- f44c32b4d: `readMergedScriptContents` runs cleanups when the main script fails and still exits with the script's status. `acceptance/selftest/cleanup-on-fail` covers it.

Verified locally against the test server: `selftest/cleanup-on-fail` and `workspace/repos/delete_by_path`. Not run on a cloud workspace.

Open:

- **Regression in `acceptance/bundle/debug/fetch-repository-info` (`Cloud = true`):** the test checks that a Git folder under `/Repos` and one outside it resolve to the same metadata. This branch moved both under `/Users` and dropped the `/Workspace` prefix, so the `/Repos` case is no longer tested, although its title still says so. Restore the original paths and keep only the trap-before-create change.
- With `GITHUB_RUN_ID` set, the `ci<RUNID>x` prefix replaces `integration-test-` and `empty-repo-sync-integration-`, so a leaked folder no longer shows which test created it. Consider `ci<RUNID>x` followed by the old prefix.
- The integration tests now pass `/Users/<me>/...` without the `/Workspace` prefix to `Repos.Create`. Check on cloud that the API accepts it. On main, `fetch-repository-info` already creates a Git folder under `/Workspace/Users` on cloud.
- Task 2.3: `acceptance/cleanup/main.go` already runs as an always-run job after the tests and destroys the bundles matching the run's `ci<RUNID>x` prefix. A sweep of Git folders with the same prefix under `/Users/<me>` and `/Repos/<me>` fits there.
- Tasks 1 and 3.

## Out of scope

The Deployment Metadata Service quota in the same workspace (50,000 deployment records) is a separate problem: deleting Git folders doesn't free it. Live deployment records numbered ~83–101 (`databricks bundle-deployments list-deployments`) and Trash was empty, so the count likely comes from orphaned records or a stale counter. That needs a fix on the service side.
