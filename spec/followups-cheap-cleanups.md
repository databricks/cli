# Follow-ups from the merged-PR audit: cheap cleanups

## Source

An audit of merged PRs looked for follow-up items that were deferred in review threads or in a PR body's "known limitations" without an issue or PR to track them. It found 13 open items. Only part of the audit survived: the rows for items 11–13 and the summary sections below. Items 1–10 are known only by the short names the audit's proposed clusters used.

## Open items

- **Items 1–5, user-facing drift fixes:**
  - name prefix on other resources (#5209)
  - bind spelling recreate (#5481)
  - `recreated_same_name` drift (#4887)
  - recreate cascade (#5123)
  - `budget_policy_id`

  These have the highest user impact and need more design work.
- **Items 6–8:** not recorded.
- **Items 9–10** are part of the "cheap cleanups" cluster, together with the `permissionsParentExists` cases from #5186. The cluster lists a permissions `--help` fixture and slimming `testing.md` (probably `.agents/rules/testing.md`), but which item is which isn't recorded.
- **Item 11:** checking whether agent rules are outdated is manual (`outdated-agent-rules.md`, #4882). Low effort: automate it as a PR check.
- **Item 12:** the `generate-schema` Taskfile target name is too generic; it only generates the JSON schema (#4882). Trivial: rename it.
- **Item 13:** the "fuzz" test is misnamed; it runs the commands and doesn't fuzz them (#5102). Trivial: rename `TestCountFuzz`.

Partly done:

- `serialized_space` marshalling still differs from dashboards, by design (#5282).
- The changelog entry for the #5454 bug: the title was fixed, the entry is unconfirmed.
- The broader "detect when an Update API appears" guard (#5123): only an assertion was added.

A revert that was never redone: #5127 (endpoint UUID persistence) was reverted in #5193, and the `recreated_same_name` drift it targeted is still open (item 3).

## Resolved since the audit

The audit listed three PRs as in flight. All have merged:

- #5611 "Make launch stage the single preview source of truth in schema codegen" (2026-06-16). It covers 3 of the 4 asks from #5443.
- #5588 "Drop stale PLACEHOLDER annotations that shadow upstream descriptions" (2026-06-17), the 4th #5443 ask. Related to #5574.
- #5587 "acc: reproduce permanent drift on permissions after out-of-band parent recreate" (2026-08-07), built on #5186's test server work.

## Deliberately parked: don't re-triage

- **Genie etag and `serialized_space` convergence (#5282): won't do.** Sending `Etag: ""` on update is a deliberate opt-out of If-Match; the server enforces it with 409 ABORTED. Revisit only if the Genie API gains a stable revision token. The RemapState 404 handling already landed.
- **Declined or investigated:**
  - #4975: the Cobra "Available Commands" inconsistency (a custom template isn't worth it).
  - #5102: fuzzing manual commands (manual commands get PR review).
  - #4887: parallel update APIs (investigated, unsafe).
  - #5424: a diff-cleanliness nit.

## Clusters the audit proposed

1. Land the in-flight PRs: done.
2. User-facing drift fixes (items 1–5).
3. Cheap cleanups (items 9–13 and #5186): this branch.
4. File `Tech Debt`-labeled GitHub issues for the open items before implementing, and from now on file one whenever a review ask is deferred. Not done.

## Status on this branch (cluster 3)

- 655ef698e: renames the Taskfile target `generate-schema` to `generate-bundle-schema` and updates every reference that existed at the branch point.
- cd3fe9241: renames `TestCountFuzz` to `TestCommandArgCounts`.
- fa2dda16c: adds the `experiments` case to `permissionsParentExists` in `libs/testserver/permissions.go`.

Not done:

- The permissions `--help` fixture and slimming `testing.md`. The exact asks couldn't be pinned down from the surviving part of the audit. Start from #5186's review threads (`gh pr view 5186 --repo databricks/cli --comments`).
- Item 11 (an automated check for outdated agent rules).

Before opening PRs: main has added new references to `generate-schema` since the branch point, in `bundle/internal/schema/annotations_file.go` (which generates the `annotations.yml` header), `bundle/internal/schema/main_test.go` and `.agents/skills/pr-checklist/SKILL.md`. After `git merge origin/main`, rename them too and regenerate the schema annotations.
