---
name: pr-review
description: Review a branch against its merge base with main as a maintainer of this repo would, looking for correctness bugs, duplicated mechanisms, poor fit with existing extension points, behavior changes on empty input, stored state that goes stale, missed precedent, user-facing naming and text, imprecise doc comments, and weak or misplaced tests. Use when asked to review a branch, a commit, or a PR in this repository.
---

# PR review

Review the change as a maintainer who knows this codebase would. The question
is both "is this correct" and "does this fit what is already here". Produce a
small number of short, specific comments that make the author look at
something they missed.

Judge the change against what the codebase already does, not against the
author's own design. The PR description tells you what the author intended;
your job includes asking whether that intent is right. "This is how the new
code is designed" never justifies a behavior on its own.

## 1. Collect the change

The review target is `HEAD` unless you were given a commit. Set `TARGET` to it
and `BASE` to its merge base with the PR's base branch:

```bash
TARGET=HEAD
git fetch origin main
BASE=$(git merge-base "$TARGET" origin/main)
git log --format=%B "$BASE..$TARGET"
git diff --stat "$BASE" "$TARGET"
git diff "$BASE" "$TARGET"
```

For a stacked PR (`gh pr view --json baseRefName` is not `main`), fetch that
branch and take `BASE` from `git merge-base "$TARGET" origin/<baseRefName>`
instead, so the parent PR's hunks are not reviewed again here.

A PR based on `main` can carry a commit cherry-picked from another open PR
that the change needs. Review the combined diff against `BASE` once. When
the description doesn't name the source PR, a
`(cherry picked from commit <sha>)` line in a commit message marks a
cherry-pick; ask which PR it comes from. Form your own view before reading
the source PR's threads, then skip an ask settled there only when `TARGET`
has its fix or the reason the maintainers accepted still holds at `TARGET`.

If the description names a stacked follow-up PR, search its whole diff for
the symbols this change adds. It shows what the new code is for: use it to
word the question about a duplicate-looking body or a test that passes for
the old function, not to drop the finding.

If the change has a PR, read its title and description to learn the intent.
Do not read existing review comments before forming your own view. List the
hunks that are not part of the change the description states: a fix riding
along with the main change belongs in its own PR (`AGENTS.md`: one change
per PR), so ask for the split. Skip that ask for a commit cherry-picked from
another open PR when the change builds on that commit and no rule under
`.agents/rules/` requires the split, as `cmdio-shared-api.md` does for a
`libs/cmdio` change. A hunk that follows from the stated change needs no
mention in the description.

When the description says the change addresses a review thread on another
PR, that thread is part of the intent. Still form your own view first, then
read it and check the new text answers the ask made there; if it answers a
different question, say which.

If you reviewed an earlier commit of this PR, this is a re-review. First look
only at which commit your own earlier reviews covered, not at their comments,
so the passes stay your own view: `<reviewed-sha>` is the latest
`Reviewed at:` line in your review bodies. If none has one, use the commit id
of your latest review that is not only replies to earlier threads: GitHub
records each reply as a review at the head of that moment, read or not.
Review what changed since then:
`git diff <reviewed-sha> "$TARGET"`. If `git merge-base <reviewed-sha>
origin/<baseRefName>` is not `$BASE`, the base moved, by a rebase or by a
merge of the base, and that diff holds the base's changes too. Then take the
PR-only diff, which replays the reviewed commit onto `$BASE` and shows only
what the author changed (a fix commit, a squash, a conflict resolution):
`git diff "$(git merge-tree --write-tree <reviewed-sha> "$BASE" | head -1)"
"$TARGET"`. This needs git 2.38 or later. The `head -1` hides a conflict, so
also run `git merge-tree --write-tree --name-only --no-messages <reviewed-sha>
"$BASE"`. If it exits 1, the replay conflicted and the paths after the tree id
are the conflicted files: the tree holds conflict markers or one side's
version for them, so compare each at `<reviewed-sha>`, `$BASE` and `$TARGET`
instead of trusting the diff. Without a conflict, an empty PR-only diff means
only the base moved.
A hunk in a file outside `git diff --no-renames --name-only "$BASE"
"$TARGET"` is not new code from the author: the PR leaves that file as
`$BASE` has it, so the hunk is a change the author dropped or, on a stacked
PR, the parent's change. Keep `--no-renames`: rename detection lists only the
new name, so a file the PR deletes would drop out.
If the reviewed commit is gone after a force-push, run
`git fetch origin <reviewed-sha>` first. After the passes, check each
earlier ask was answered or addressed, as step 5 under Before printing says.
Re-check the description against the new commits.

Judge the code at `TARGET`. Separately, check what a merge into the PR's
base branch would hit: `git rev-list --count "$BASE"..origin/main` and
`git merge-tree --write-tree --name-only "$TARGET" origin/main`, with
`origin/<baseRefName>` in place of `origin/main` for a stacked PR, so a
conflict the parent PR has with main is reported once, on the parent. GitHub
flags the conflict too, but not where things went: if files the change
touches were moved, split or deleted there, or a convention it follows
changed (changelog location, test matrix variables), say so in the review
body with the new location, so the author rebases before the next round.
This check reports moves and convention changes. It does not re-review
main's own changes.

A clean `git merge-tree` proves only that there is no text conflict. It does
not prove the merged tree builds: main can remove or rename a symbol the
change calls, or the change can delete one that main now calls, and neither
shows as a conflict. So when main has commits since `$BASE`, check the merged
tree, whatever files those commits touch. Skip this check when every file the
change touches matches `ignoredPatterns` in `tools/testmask/targets.go`, such
as `.agents/**`: those never affect test results, and CI skips
`task test (...)` for such a change, so vet would only check main. Grep each
symbol the PR deletes or renames, and each existing symbol it newly calls, in
the tree that the `git merge-tree` line prints: `git grep <symbol> <tree-oid>`
searches it without a checkout. Any caller of a deleted symbol left there,
even in a file the PR edited, or no definition for a called one, is a break.
Name that caller or the removed symbol in the review body, so the author knows
what to fix on rebase. Vet and test the merged tree only when CI has not built
it. CI builds the PR head merged with main on every run, so skip them when
a `build` run for the head commit has every `task test (...)` job
conclude `success`, the `check` run for it has its `lint` job conclude
`success`, and both were created after main's latest push run. `task test`
compiles only the `TEST_PACKAGES` in `Taskfile.yml`; lint type-checks the
rest, such as the `experimental/aitools` packages, which only the
`test-exp-aitools` task tests.
Get the runs with `gh run list --workflow build --branch <headRefName> --json
databaseId,headSha,createdAt`, the same with `--workflow check`, and
`gh run list --workflow build --branch <baseRefName> --event push -L 1 --json
headSha,createdAt`. Check the jobs with `gh run view <id> --json jobs`. If the
push run's `headSha` is not `origin/<baseRefName>`, main has moved since, so
run them. For a stacked PR, always run them: `build` runs on push only for
main, so there is no push run to compare. When they run, check out `TARGET`
detached in a throwaway worktree
(`git worktree add --detach <dir> "$TARGET"`) and run
`git merge --no-commit --no-ff origin/<baseRefName>` there. Use
`go vet ./...` in the root module and in `tools`, plus the touched
packages' tests. Skip `tools/task`: it has no Go packages, so vet exits 1
there. Do not use `git archive` for this:
acceptance tests and tools such as `tools/list_embeds.py` need a real
checkout with `.git`. Unlike `go build ./...`, vet also type-checks
`_test.go` files, so it catches a caller in any package main changed, tests
included, which the grep can miss. Only its type errors are breaks; leave
analyzer warnings to lint. Decide the conflict skips before making the
worktree: when `git merge-tree --write-tree --name-only` exits 1, it lists
each conflicted path after the tree. Then skip the tests until the author
rebases. Skip vet too when a `.go`, `go.mod` or `go.sum` file conflicts:
vet reads the markers as syntax errors and then type-checks neither that
package nor any package importing it, so nothing is left to run and no
worktree is needed. The trial merge and the tests tell a
text conflict in an edited function, which needs a resolution, from a semantic
one, which vet and the tests catch.
If you made a worktree, clean it up with `git -C <dir> merge --abort`, then
`git worktree remove <dir>`.
Use `git worktree remove --force <dir>` if the abort fails.

Read every changed non-generated file in full at `TARGET`, not just the hunks
(`git show "$TARGET":path`). Skim generated files (schemas, codegen output,
acceptance test output) only to confirm they follow from the source change;
CI already fails on stale generated output, so do not regenerate locally.
Read the repo's agent rules that apply to the changed files, under
`.agents/rules/` (testing, comments, language style guides).

## 2. Build situational awareness

Before judging the change, find what it touches in the rest of the codebase.
For every new type, function, flag, env var, config field, or code path:

- Search the codebase at `TARGET` (`git grep`) for code that already does the
  same job: the same noun combined with the same verb ("resolve", "match",
  "load", "parse", "retry"). Look in the same package first, then callers.
- Read the callers of the functions the change modifies, and the code that
  runs before and after the new code.
- Look for the helper the codebase normally uses for the small things the
  change does by hand: reading env vars, parsing booleans, normalizing paths
  or hosts, formatting errors, retrying. In this repo, `libs/env` has `Get`,
  `Lookup` and `GetBool`.
- When the change edits a constant, regex or literal, also grep a distinctive
  fragment of the old value: copies of a constant do not share its name.
  Under a "keep in sync with X" comment, check every copy, not only the ones
  the comment lists, and check that the parity test has an input that
  exercises the change.
- When the change deletes or renames something comments refer to by name
  (a `Badness` entry in `test.toml`, a `Cloud = false` or
  `CloudEnvs.<cloud> = false` line or an `EnvMatrixExclude` entry that
  disables a test, a TODO, an issue link),
  grep for the comments that point at it ("see the test's Badness note").
  Pointers often name the test instead ("tracked by
  bundle/dms/empty-grants"), so also grep the test's directory path
  outside that directory. The pointer is outside the diff, and the change
  leaves it dangling.
- For every new option, flag or branch, find the concrete input that makes
  it do something (a file, a directory, an API response, a config value) and
  confirm that input can still be produced at `TARGET`. A mechanism whose
  trigger no longer exists is a finding.
- When the change touches a resource in `bundle/direct/dresources`, read that
  directory's `README.md`, "Partial progress". Each step that may fail or take
  long after the resource exists needs a `dresources.Progress` call before it.
  For each such step of `DoCreate`, and for a failed or skipped `WaitAfterCreate`
  (the `StateBeforeWait` state), check that when the next plan schedules an
  update from the state it leaves, `DoUpdate` finishes the resource and is
  idempotent: the framework never repeats the create of a recorded resource.
- When the change configures a pinned third-party action or tool, read that
  tool's README or source at the pinned version
  (`gh api repos/<owner>/<repo>/contents/README.md?ref=<sha>`) and verify
  each option and default the change relies on.

Note, for yourself, how the new code differs from each existing piece you
find.

## 3. Required passes

Do every pass. Passes 1, 4, 5, 6, 7 and 8 each produce a table for the
worksheet, even when they find nothing; filling in the table is how you find
the comments. Each finding must be backed by code you read; drop anything you
can't point to, and re-check it against the code before keeping it. Comment
on code the change adds or modifies, not on pre-existing issues next to it.

1. **Correctness.** For each changed function, trace the main path and the
   edge cases: nil or empty values, errors that are dropped or wrapped
   inconsistently, loops and early returns, concurrency and shared state,
   resources that aren't closed, off-by-one and ordering assumptions, and
   behavior that differs between platforms. For a new goroutine fan-out,
   write down what bounds the number live at once and what each allocates.
   If the change ships any Go benchmark, run it with `-benchmem`. For bundle
   config changes, run the edge inputs through `bundle validate` in a
   scratch directory and quote the real output in the comment. When a fix
   lets an invalid input pass, check whether `bundle validate` or the
   deploy code still rejects it before the run (an API rejection at deploy
   time is a pass 9 claim), and flag the fix if nothing does.
   For a race, write down its preconditions: which fault (a timeout, a
   lost response, a 5xx), which second actor, and how wide the window is.
   Then check what BASE does under the same interleaving. When BASE fails
   the same way with a window at least as wide, and the change does not
   claim to close the race, the finding is a design question, not a bug.
   Table: `line | input or state | what happens | is that right?`
   For a cache or memo, write down the key and every input
   the cached result depends on. Check that the key covers each of them, so
   two calls that differ only in an input the key leaves out cannot share a
   result. Run such a pair through the change to see whether they share one.
   Count hits and misses in the real caller at the default GOMAXPROCS, where
   concurrent first calls can all miss, and how often one CLI process calls
   the cached function, each at BASE and at TARGET; a new cache has no hits
   or misses at BASE. A per-op benchmark drop can be a gain that no single
   CLI run sees.
   For any speed-up in code the CLI runs, cached or not, ask in the review
   body, not as a nit, for a before and after on a realistic input, with the
   cold first call timed apart from warm calls, instead of a claim. Also ask
   for a benchmark case on an input that takes the expensive path, not only
   the shipped input, which can hide an allocation cliff. A `sync.OnceValue`
   that moves work out of `init()` or a package-level `var`, as
   `.agents/rules/style-guide-go.md` requires, needs only the list of inputs.
   Table: `cache (line) | key | inputs the result depends on | covered? |
   hits and misses at BASE / TARGET | calls per CLI process at BASE / TARGET`
2. **One mechanism per job.** Does the change add a second way to do
   something the codebase already does, or copy logic that now has to be kept
   in sync ("same logic as X")? Point at the existing one and ask how they
   differ and whether they can be unified. If they legitimately differ, check
   that the new one's doc comment says how.
3. **Use the existing extension point.** If the codebase composes behavior
   through a chain or registry (loaders, mutators, middleware, hooks, resource
   adapters), new behavior should plug into it instead of being special-cased
   in a caller. Say where it would go and what that buys. In particular, a
   step that reads remote or stored state to decide what to do (recreate,
   skip, migrate) usually belongs where the framework already reads state,
   such as a resource's read or diff method, not in a later step.
4. **Every new error path.** List each error return the change adds. For
   each, write down the input that reaches it and ask whether that input
   should fail at all. First write `Feature acts on: ...`: the input the
   change was introduced to handle, not every input it reads. When that input
   is absent, the code should normally leave the existing behavior in place.
   Fill "without the change" by tracing the same input through the code at
   `BASE`, not by restating the new code. "The new code requires it" is not a
   reason to answer "yes".
   Table: `line | input that reaches it | what happens without the change |
   should it fail?`
   Then list each place the change turns a failure into something else: a
   fallback, a `nil` or `false` return, a default after a parse error, a
   flag it ignores, a wait that cannot see the process exit. Write down what
   the caller sees. A 5xx, timeout or parse error that reads as success or
   as a definite "no" is a bug when the caller acts on it, for example by
   deleting a marker or skipping a step, unless pass 1's BASE comparison
   makes it a design question. For each early return on a failure
   branch, list what the success path records, unlocks or deletes, and
   check that the failure path does it too, on a context the failure did
   not cancel. For each new or changed retry, list the calls it replays and
   the total wait. A write whose response can be lost needs a read-back,
   not a replay, unless pass 1's BASE comparison makes it a design
   question. The total wait must stay under the caller's timeout.
   Table: `line | failure | what the caller sees | what the failure path
   skips | replayed calls, total wait vs timeout`
5. **Sibling routes check the same things.** Find the routes in the change
   that accept, select or process the same kind of object differently (for
   example create vs update, matched by value vs named explicitly, deploy vs
   destroy). Write down what the change promises, from the description and
   doc comments, and list per route which promises it keeps. If one route
   checks or handles something its sibling doesn't, ask about it as a short
   question.
   Table: `route (line) | promised property | handled here? (line or "no")`
6. **Every new env var, flag, config field and output field.** Check the name
   first: it is user-facing API and should use words users already see in
   config, docs and output, not an internal term from the implementation.
   Then check how the value is used: a presence-only check on an on/off
   switch means `false` and `0` turn it on. Check that new config fields
   follow how similar existing fields are declared, validated and documented.
   A field that newly accepts another YAML kind (a sequence where only a
   string was allowed) is new config API too: check that
   `bundle/schema/jsonschema.json` was regenerated to match.
   Table: `line | name | user-facing word or internal term? | how the value is
   used | existing precedent`
7. **Stored values over time.** For every value the change writes to state,
   files or caches, write down when it is first written, when it is updated,
   and who reads it later. Ask whether it goes stale after the first write,
   whether comments and output describe that lifecycle correctly, and what
   should happen when the stored value disagrees with the source of truth
   (often: an error, not a silent fallback). A marker or feature flag the
   code reads to decide whether to act is a stored value too: list who
   writes it and whether the change's new write path sets it.
   When the change reads, migrates or rejects what an earlier release
   wrote (state, a saved plan, a lock file), run that release on the same
   input. Use a `Release(...)` fixture from `acceptance/fixtures/oldcli/`
   and call its `$CLI_<version>` next to `$CLI` in the script, because a
   test that edits the input by hand shows only the new code's view. Run
   a plan or deploy from each CLI version through the other. Use
   `-useversion <version>` only to rerun a whole test under an old
   release, since it replaces `$CLI`. For what an older CLI refuses, read
   its state check at that release's tag: `migrateState` in
   `bundle/direct/dstate/migrate.go`, or `state.go` before that file
   existed, which runs before any feature list is read. Read the plan
   version check in `bundle/deployplan/plan.go` there too. Find the first
   release that knows a new marker or feature with
   `git tag -l 'v*' --contains <commit> --sort=version:refname | head -1`,
   since a plain `git tag --contains` sorts by name and lists `snapshot`.
   Table: `value (line) | written when | updated when | read by | can it
   disagree with the source of truth, and what happens then?`
8. **Every new doc comment.** List them. For Go:

   ```bash
   git diff "$BASE" "$TARGET" -- '*.go' ':!*_test.go' | grep -E '^\+(//|func |type |var |const )'
   ```

   `.agents/rules/comments.md` applies to Python, shell and YAML as well, so
   when the change touches those, list their added comments the same way
   (`'*.py'` with `^\+(#|def |class )`, `'*.sh'` and `'*.yml'` with `^\+#`).
   Docstrings and `--help` text in `acceptance/bin/*.py` count, and so does
   the doc comment of a new test function when the change is test-only;
   otherwise those passes come up empty for exactly the changes where the
   comment is the point. Notes in acceptance tests count too. Grep the
   added lines of `'*/test.toml'`, `'*/script'`, `'*/script.prepare'`,
   `'*/script.cleanup'` and `'*/_script'` with
   `^\+.*(#|Badness)`. That covers indented and trailing `#` comments and
   `title "Badness: ..."` in scripts. Check each against the golden output
   and the `script` titles, and grep the API or helper names it mentions
   in the code and the pinned SDK. List the removed lines too
   (`^-.*(#|Badness)`): a change can delete a note while the output still
   has the bug. Check that the golden output at `TARGET` no longer shows
   what each removed note described. A removed note is fine when the same
   change says why the behavior is expected instead: a replacing comment,
   a linked issue or the description. Ask only when a note is gone with
   neither a fix in the output nor a reason.
   Each comment above a new top-level declaration goes in the table. It
   should say what is decided, from which input, and where the result comes
   from. Flag comments that are wrong, that blur similar nouns, or that
   describe the mechanism but not the intent. Offer the sharper sentence.
   Check how a local tool behaves (a shell, a terminal) by running it, not
   by reading only the Go code; your shell has no TTY, so run terminal
   behavior under a pty. Run the CLI's own prompts, pickers, spinners,
   pagers and color as a ptytest tape in a scratch acceptance directory:
   `script` does not answer the terminal queries some of them wait on, and
   it passes the agent variables on. The tape's text report drops colors
   and styles; check a claim about them with `--svg` or `--raw FILE`.
   For other tools, prefix both forms with
   `env -u CI -u NO_COLOR TERM=xterm-256color`: `TERM=dumb` turns color off
   for grep and ls, and tools built on termenv also turn it off for
   `NO_COLOR` and for the `CI=true` that GitHub Actions sets:
   `env -u CI -u NO_COLOR TERM=xterm-256color script -qec '<cmd>' /dev/null`
   on Linux, or on macOS
   `env -u CI -u NO_COLOR TERM=xterm-256color script -q /dev/null <cmd>`.
   Without `-e`, Linux `script` exits 0 when `<cmd>` fails, and without the
   file argument, `script` writes a `typescript` file into the checkout.
   Leave API claims to pass 9 (the Integration Tests run or the author)
   instead of calling a real workspace. An example a comment cites as its
   reason must exist at `TARGET`, or, for a comment that justifies
   compatibility with what older versions wrote, in a released version
   instead.
   Also look for code that works around surprising behavior of an API or
   tool (adds a suffix, strips a prefix, retries a specific error) without
   a comment saying why; ask why it happens. When a new comment states such
   a quirk, check that the other callers of the same API agree with it.
   When a comment or `Badness` note says something is disabled until a bug
   is fixed ("Re-enable once", "known issue, see #N"), check that the bug
   still exists. Find the commit that added the disabling line with
   `git blame -s -L '/^<key> = /,+1' "$TARGET" -- <file>` (or `-L` on the
   commented-out step), where `<key>` is the setting the note is about:
   `Cloud`, `CloudEnvs\.<cloud>` or `EnvMatrixExclude\.<name>`. The space
   after `Cloud` stops it matching `CloudSlow` or `CloudEnvs`. Blame follows
   renames and the anchored pattern skips comments that mention the
   setting; `git log -S` can return a later rewording or a rename instead.
   Blame returns the line's last edit: if that commit only changed a
   trailing comment on the line, blame again at `<commit>^`. A commit in
   `$BASE..$TARGET` means the change adds the disable, so there is no fix
   to look for. Otherwise search `<that commit>..origin/main` with
   `git log -S '<name>'` (no pathspec) for each API or helper the note names,
   `git log -L :<func>:<file>` for a fix inside its body,
   `git log -- <file the note names>`, and a separate
   `git log -E --grep '(#|/)N\b'` (combined with `-S`, git ANDs the
   terms); the `/` matches a fix that links the issue by URL.
   If the note says the failure only shows on a real workspace, a local
   run passes either way, whatever `Cloud` says. Read the recorded requests
   in the golden and the code the note names; if they don't settle it, say
   a cloud run is needed rather than calling the bug fixed or still open.
   That run needs every disable lifted in a scratch commit: `Cloud = true`
   in the test's `test.toml`, no `CloudEnvs.<cloud> = false` for the cloud
   you run on, and no `EnvMatrixExclude` entry for the variant, since
   naming the test lifts none of them. Check that the log shows the
   variant ran, not a "Disabled via ..." skip.
   If the note is not workspace-only, run the disabled steps in a scratch
   copy.
   Table: `line | what the comment claims | what the code does | precise
   enough?`
9. **Tests.** Review test code as carefully as the code under test.
   - Level: follow `.agents/rules/testing.md`. User-visible CLI behavior and
     the bundle mutator pipeline are tested with acceptance tests first; pure
     functions and helpers with unit tests next to the existing ones. Flag a
     unit test that should be an acceptance test, and logic with many input
     combinations that has no unit tests (name a case they would catch).
   - Look at `gh pr checks` before running tests locally: the
     `task test (linux, ...)` jobs run the whole suite and the windows and
     macos cells always include the tests the PR changed, so a green build
     shows them passing under the toolchain pinned in `go.mod`. No job runs
     another Go version, so run the changed acceptance tests under one
     (`GOTOOLCHAIN=goX.Y.Z` downloads it): a golden whose values change
     across toolchains asserts the standard library, not the CLI, and would
     fail only on the next `Bump Go toolchain` PR. If `gh pr checks` reports
     no checks for the head, say so in Evidence and run the changed tests
     locally; missing checks are not a green build. For a change to the
     acceptance harness or to CI test selection, a green cell shows the
     suite passed, not that the new path ran: grep the job log
     (`gh run view --job <id> --log`) for output only that path produces,
     such as a test name it should now select or skip, the harness's
     `Selected N changed tests` line and the names it lists, the counts in
     its `Summary (dirs)` line, or a message it prints. The `Selected`
     line prints only where selection is on: the windows and macos cells
     of a PR, and the PR cloud run. The linux cells print none of it. The
     cloud run's job is in `databricks-eng/eng-dev-ecosystem`, so its
     `gh run view` needs `-R databricks-eng/eng-dev-ecosystem`. A line the
     change adds to a workflow or `Taskfile.yml` is in the log either way,
     since Actions echoes each step's script and `env:` and Task echoes each
     command. If the new path prints nothing, ask in the review body how it
     was verified.
     Run the changed acceptance tests with
     `GOTOOLCHAIN=goX.Y.Z ./task local-select`: the harness selects the
     changed tests and variants itself, names them in its
     `Selected N changed tests` line and runs them with `-v`. It selects at
     most 50 tests by default and counts the rest only as `K not selected`
     in that line, so unless it says `0 not selected`, rerun with a higher
     `DATABRICKS_TEST_SELECT_CHANGED`.
     To rerun one test, take its patterns from
     `go run ./acceptance/internal/selection/cmd` (it has the same limit,
     set with `-limit`), which anchors every element and prints one or more
     per changed test, each as a score and a full pattern rooted at
     `^TestAccept$` or `^TestInvariant$`: drop the score and run
     `GOTOOLCHAIN=goX.Y.Z go test ./acceptance -run '<pattern>' -v`.
     Don't write the pattern by hand: Go matches each part between `/`
     outside parentheses against one level of the test name, so
     `TestAccept/(a/b|c/d)` matches `(a/b|c/d)` against `a` alone, and that
     or a misspelled dir selects nothing and still exits 0.
     Before trusting the run, check each changed dir's own lines: a
     `--- PASS: TestAccept/<dir> (` line, and for a dir with a non-empty
     EnvMatrix list at least one variant `--- PASS` line. A suite under
     `bundle/invariant/` runs as `TestInvariant/<suite>`, and one with an
     EnvMatrix prints only its variant lines. `TestInvariant` runs every
     changed suite with no limit and doesn't list them in the
     `Selected N changed tests` line.
     The harness makes a variant only where the selection covers it and no
     `EnvMatrixExclude` drops it, and it skips a selected dir with none,
     so a missing line is a miss. A `--- FAIL` under
     the dir fails it. A `--- SKIP` line is not a run. A bare
     `--- PASS: TestAccept` is printed even when every directory was filtered
     out, and the `Summary (dirs)` line counts skips as runs, so neither
     proves that a change ran.
   - A red check is not always a failing test. Open the failed job's log
     (`gh run view --job <id> --log-failed`) before calling CI red or green.
     `lint` also runs `task fmt`, so yamlfmt can fail there, for example on
     a column-0 marker comment in an acceptance `databricks.yml`. A red
     `lint` or `validate-generated` job is a finding: one body line naming
     the job and the file in its diff. That can be a file the PR adds or
     changes, or output it never touched (`bundle/schema/jsonschema.json`
     after a struct change). Keep only a red regression-report step out of
     the verdict ("Upload report", or the comment post on a `createComment`
     or `updateComment` API error) when no test fails, and say so in one
     line. Every other red step counts, such as the `test` job's check that
     the run changed no files, which a stale `out.test.toml` fails. PR jobs
     run on the merge commit with main: when the failing test passes
     locally at the head commit, the cause came from main, so follow its
     convention after rebasing. Only required checks block; list them with
     `gh pr checks --required`. A misplaced `.nextchanges/` fragment fails
     the required `lint` job too (`task checks`), so only a failure in the
     `preview` render step gets one inline comment on its line instead. If
     a job is still running, say so in Evidence; for `validate-generated`,
     check whether `task generate-check` reads any file the PR touches.
   - Does each new or changed test show the effect it claims? The output
     should include the state after the action (list or print it again after
     a sync, a deploy or a migration) and the exact value the change is
     about, not just a successful exit. For a test that pins a fix, read the
     Regression test report comment on the PR first, and only that comment
     (`gh pr view --comments` prints every review too):

     ```bash
     gh api --paginate "repos/<owner>/<repo>/issues/<number>/comments" --jq '.[] | select(.user.login == "github-actions[bot]" and (.body | startswith("## Regression test report"))) | .body'
     ```

     The report comes from a run of the changed acceptance tests against main
     and the latest release, so, for a fix in the CLI binary, a test under
     `regression=` fails without the fix, one under `unreleased=` fails
     without it only when the fix is already on main, and one under
     `coverage=` passes without it unless the fix is already released. A test
     under `skipped=` did not run on the branch, so the report says nothing
     about it. Revert the fix locally and run the test only when the report
     cannot tell: a unit test, a test it did not select or that it lists under
     `skipped=`, a released fix, a fix with several
     parts (the main column reverts them all at once), or, for a test under
     `coverage=` or `unreleased=` (both pass with main's CLI), a fix in code
     that the test runs from the branch outside the CLI binary: `acceptance/`
     code and scripts (`internal/`, `bin/`, `script.prepare`), `python/` (the
     databricks-bundles wheel), `libs/testdiff`, `libs/testserver`,
     `libs/testproxy`, and the CLI packages a harness helper calls during the
     test, such as `libs/aitools/mcp/agentconfig` (used by
     `acceptance/internal/fakeagent`) or `libs/notebook` (used by
     `libs/testserver`). The report swaps only the CLI binary, so for such a
     fix restore only the fix's hunks from `BASE` and keep the tests: some
     `acceptance/bin` helpers carry their doctests (`task doctest`) in the
     same file. For a generator fix, also revert the generated files it
     produces. When the fix has several parts, revert
     only the part the test targets. A variant that still passes does not
     assert the claim. A test that records a bug ahead of its fix (a `Badness`
     note) has nothing to revert: when the description links the fix PR, apply
     its production hunk and check that the output changes where the note
     says. Otherwise, find the golden line that shows the behavior the note
     calls wrong, and check that the note or a script comment says what the
     right output would be. Either way, check that the test's `Badness` notes
     together account for every wrong line in the golden and name each cause
     behind them, so a second cause does not stay unexplained. For a test
     that asserts an invariant over existing types or files, run a scratch
     positive control to see the check fire, and compare the check with the
     walker or helper the repo already uses for that traversal.
   - When the change adds or enables a lint rule, edits a linter config, or
     adds, narrows or removes an allowlist entry, prove the rule still fires.
     Put one violation in a scratch copy, in the module the rule covers,
     and run its linter: `task lint-go-root` for the root module,
     `task lint-go-tools` for `tools/` (gocritic is off there, so
     ruleguard cannot fire), and `task lint-python` for ruff. Then run it
     on the clean tree and expect a pass. A clean run cannot tell a rule
     that is on from one that never fires.
   - For a depguard entry, add a file the entry should reject, at a path its
     `files` globs match. An added `!` exclusion rejects nothing, so put
     its probe just outside it (a subdirectory of a `*.go` glob) and
     expect a report. Then run only depguard, from the repo root:
     ```bash
     go tool -modfile=tools/go.mod golangci-lint run \
       --allow-parallel-runners --enable-only depguard ./...
     ```
     The globs match absolute paths; a probe they miss passes silently.
   - For an import ban, put the probe in a package the banned package does
     not import, since importing it back is a cycle that fails to compile.
     Read the whole lint output, not only the exit code: a compile error in
     the probe can end the run before the ban is reported.
   - For a linter version bump, run the old and new versions on the same tree
     with `//nolint` directives removed, and diff the findings. Use
     `task --force lint-go-root` and `task --force lint-go-tools`, or
     `task --force lint-python`, since Task does not hash the pin and
     would skip the rerun. A green run shows no new findings, not that the
     old ones are still reported. Probe the rules that take patterns, such
     as depguard lists and revive excludes.
   - For a stacked PR, before building a scratch check, read the parent
     branch's tests for a harness, such as a real SDK client over `httptest`,
     that already runs the code.
   - When the change adds a branch, guard or wrapped return, or a new
     mechanism (batching, a lookup by index), break each one in turn in a
     scratch copy and rerun the package and the nearest acceptance
     directory. When the PR has a Coverage comment (posted only when the head
     commit message has `with-coverage`) and its `PR:` commit is the head under
     review, its changed lines that no test ran say where to look first: break
     each of them too, and ask for a test only when that mutation stays green.
     Its line numbers are those of GitHub's merge of that commit into main, so
     they can be off when main changed the file above the hunk. Most PRs have
     no such comment, and an older one stays after a push without
     `with-coverage`, so skip the list otherwise.
     For a branch that only Windows or macOS runs, check that a test in
     that OS's cell reaches it and that its output shows the effect,
     instead of mutating it on Linux, which never runs the branch, so the
     mutation passes. On a PR those cells run only a sample of the
     unchanged acceptance tests (`TESTS_SELECT_SUBSET_PCT`): ask for an
     unchanged one to be named in the last commit message so that the
     cell runs it (`acceptance/README.md`). A mutation that stays green has
     three causes: the test that catches it was not in the rerun, no test
     reaches the branch, or no output shows its effect. Rule out the first
     before asking for a test: grep for tests that assert the affected
     output (the error text, the field, the golden line), often in another
     package such as `bundle/tests`, and run them. For the second, name the
     input that reaches the branch. For the third, name the input that
     tells the two versions apart (two batch elements, an error on the
     second item), or the missing assertion. Skip guards whose removal no
     user could see.
   - For a race or flake fix, or a lock, flag or wait that orders two
     goroutines, a green build shows nothing: no CI job runs `-race`, and
     a test that fails only sometimes rarely shows in the Regression test
     report, so a test under `coverage=` there is not a missing assertion.
     Build the changed packages twice with `go test -race -c -o <dir>/`,
     one dir each: at the head, and at the head with only the fix's hunks
     restored from `BASE`, keeping the tests (as in the Regression test
     bullet). Run each new or changed test 100 times per binary in a shell
     loop with `-test.run <name> -test.count 1`: one process reports a
     repeated race once, so `-test.count 100` shows 1 failure at most. A
     run that prints `no tests to run` exits 0; treat it as a setup error.
     Put both counts in Evidence next to pass 1's reading of the
     precondition and window, since a test that never injects the fault
     passes at both. Acceptance tests run a CLI built without `-race`, so
     for a race in CLI code build one with `go build -race`, pass it with
     `-clipath` and look for `WARNING: DATA RACE` in the output.
   - Break each part of the ordering on its own (the flag, the order of
     the two writes, the wait), not the guard as a whole: one race test
     failed 20 of 20 without its flag but passed 300 of 300 without its
     wait. Count which branch the code takes over those runs, with a
     scratch copy that prints a line per branch: a test named for the
     fallback can take the normal path every time.
   - A wait for a counter value or for the first line of output is a
     timing margin. Slow the side that produces it (a sleep in a scratch
     copy of the producer, not before the wait) and rerun, since a passing
     run under load does not rule the margin out. When the author forces
     one ordering with a hold, run the other ordering once in a scratch
     test and say in Evidence what covers it.
   - When a script or helper changes only to keep goldens equal across
     `EnvMatrix` variants (a `nostamp` pipe, a new scrub pattern), restore it
     from `BASE` and run the variant it targets; a change that passes without
     it is dead at this commit. For a change to a shared helper under
     `acceptance/bin`, check that some golden shows each new option doing
     something.
   - Lift each new or changed entry that skips a case or hides output
     (`FaultSkip`, `EnvMatrixExclude`, `SuppressLines`, `Repls`, a harness
     `t.Skip`) in a scratch copy and rerun in the mode the entry applies
     in: `-fault '<METHOD /path> #n <kind>'` or `-faultcount all` for
     `FaultSkip` and fault-only `SuppressLines`, a cloud run for
     `CONFIG_Cloud` exclusions. A pass means the entry is dead; a failure
     unlike its stated reason means the note is wrong. Check that the log
     shows the fault fired or the variant ran, not a "Disabled via ..."
     skip.
   - Check its width: with the entry lifted, run a case it matches but its
     reason does not cover: a sibling key in the entry's mode, or the same
     key with the mode off (a local run for an exclusion whose reason is
     cloud-only). A pass means the entry is too wide and hides coverage.
   - When an entry keys on less than what decides the failure (a request
     path when the variant or config decides), run each item once per
     variant and config. An item that passes in one hides coverage there.
   - A harness `t.Skip` that fires when setup fails (no fault placed, no
     trigger found) hides a broken test. Ask for a failure there, with an
     explicit exclusion for the known cases.
   - The fake server in `libs/testserver` only returns what its handlers were
     taught, so a test that records the request, or a handler that echoes a
     field back, shows what the CLI sends, not what the API accepts. When the
     change sends a new field, a new value format (paths, identifiers,
     durations) or a new call to a real API, and no test covering it has
     `Cloud = true` (`Cloud` is inherited, so check `out.test.toml`), look at
     `gh pr checks` first: the PR cloud run selects the tests whose
     directories changed (`DATABRICKS_TEST_SELECT_CHANGED`), so a passing
     Integration Tests run answers the question for those. It does not cover
     a test in another directory that picks the change up through a shared
     template or helper; for that one, or when there is no cloud run and the
     description does not mention a real workspace, ask in a review comment
     whether it was verified against one.
   - The eng-dev-ecosystem-bot "Integration test report" comment counts, per
     cloud, the acceptance tests that passed or were skipped, and names in
     its per-test table only those with another result: a changed test
     missing from that table is not proof it ran. Use the report when the
     PR cloud run itself is not readable. In it, flaky means fail-then-pass
     on rerun, RECOVERED means the test is listed in `known_failures.txt`
     on the `ciconfig` branch and passed, and KNOWN means it is listed and
     failed. A listed failure does not fail the job, so a green Integration
     Tests check does not show that a listed changed test passed. On a
     flake-fix PR, compare the error in a flaky changed test's failed
     attempt with the one the PR fixes before treating the mark as
     evidence the fix did not work. Print the attempt's output with the
     head commit of the PR:

     ```bash
     DECO_REPO=databricks-eng/eng-dev-ecosystem \
       uv run tools/gh_report.py --commit <head sha> --output --filter <test>
     ```

     If that repo is not readable, ask the author for the error. If the
     test is listed in `known_failures.txt`, the comment at the end of its
     line, or else the comment above its group of lines, names the error
     it was listed for.
   - In a `Cloud = true` test, scan the golden output for host-dependent
     tokens (`?w=[WORKSPACE_ID]`, `?o=`) and check that a `Repls` entry
     strips them; Azure and GCP hosts omit the workspace query parameter.
   - Are fixtures readable? Prefer generating archives and other binary
     inputs in the test script over committing opaque files.
   - Does the test reuse the repo's existing test helpers and scripts, and
     keep helpers that a planned follow-up will need again?
   - One long script that walks many failure modes is hard to review:
     suggest splitting it by category, unless its sections share setup that
     is expensive to repeat in a cloud run (a deploy, a break-glass call).
   - A test whose PR description or script comment calls its output a bug or
     known gap needs a `Badness` note, as `.agents/rules/testing.md` says,
     so the known bug is recorded. Ask for it in an inline comment, not as a
     nit, since an open nit thread gets no follow-up (section 4, step 6).
     `out.test.toml` does not list `Badness`, so look in the test's and its
     parents' `test.toml` and the script.
   - When a PR adds a `Badness`, grep other tests of the same field or rule
     for goldens that pin the same wrong value with no note. A fix to the
     code that produces the value, in a scratch copy, shows which goldens it
     would change. List tests the PR doesn't touch in one line of the review
     body, not inline, and ask for the same note in them in this PR or for a
     reason their value is right.
10. **User-facing text.** Read every new or changed changelog fragment
    (`.nextchanges/`), error message, warning and help text. It should be
    short, accurate and written for users, follow `.nextchanges/README.md`
    for changelog entries, and reuse an existing constant instead of
    repeating the same text in several places. When the change lifts or
    alters a restriction, grep for the existing messages that describe the
    old behavior (the refusal, its hint): no hunk touches them, yet the
    change makes them wrong. When the change is user-visible and adds no
    `.nextchanges/` fragment, ask for one.
11. **The PR description.** Check it against the diff at `TARGET` with the
    rules in `.agents/skills/pr-checklist/SKILL.md` ("PR description"). Check
    its factual claims as you would a doc comment. A claim about an input must
    hold for the value the code sees, after the mutators that run before it,
    and a "behaves as before" claim must hold on every caller path, not only
    the common one. A claim the code no longer matches, or a user-visible
    change it doesn't mention, is a finding. If it is too long by that file's
    measure (over 3,000 characters, or one of the patterns it lists), write
    the replacement in the review body: the template's sections, every linked
    issue and URL kept, nothing the diff doesn't support.

Skip formatting, naming of internal identifiers, anything a linter catches,
and questions about defensive checks.

## 4. Write the comments

**Coverage.** Every problem you confirmed gets a comment, unless the drop
rule below applies. There is no target count: a small change may need one
comment and a large one fifteen or more. Never drop a real finding to keep
the review short, and never pad a review with weak ones to look thorough. A
problem row in the worksheet is dropped only if re-checking the code shows it
is wrong, already handled, or documented as intended (in a comment, a test,
or the description), or, for a problem already there at `<reviewed-sha>`
that the new commits leave as it was, below the re-review bar; say which in
the Evidence section.

On a re-review the bar is higher for a problem that was already there at
`<reviewed-sha>` and that the new commits leave as it was. Comment on it only
for what users can hit, data loss, a security or compatibility problem, or an
earlier ask of another reviewer's left unanswered. Code the new commits add,
change or remove gets the coverage above, as on a first review: every hunk in
the diff from section 1 (`git diff <reviewed-sha> "$TARGET" -- <path>`, or
the PR-only diff when the base moved). So does a problem the new commits
introduce or expose in a line they leave as it was, such as a comment in
another file that a fix makes wrong.
An earlier ask of yours that the new commits leave
unanswered or incomplete gets one follow-up across all rounds, then its open
thread goes in the review body. List the rest, and that ask once it has had
its follow-up, under Evidence as not raised. If nothing remains, leave Inline
comments empty.

**Each comment must:**
- Point at the single line where a reader would trip (the error return, the
  vague comment, the presence check, the copied block).
- Say what is wrong in terms of behavior, with a concrete input and outcome:
  "With a plan saved while the snapshot was clean, `deploy --plan --force`
  stays on the modified snapshot, while `bundle deploy --force` moves to a
  fresh one". Name the other code involved by file and symbol when the
  comment depends on it.
- End with what you want: the change you'd make, or the question the author
  needs to answer. "Can we reuse `X` from `path`?", "Should this fail
  instead?". A comment that only describes is not finished.

**Voice:**
- Short and plain: usually one to three sentences, more only when the
  consequence needs a second example. No headings, bullets or severity labels
  inside a comment. Don't restate the code or list test cases.
- Prefer a question when the author may know something you don't: "We don't
  check X here?", "Can you look at how this differs from Y and whether they
  can be unified?"
- State what you expected when the code contradicts it: "I thought this
  would fall back to Y."
- Give an out on genuine judgment calls ("or is this not worth it?"), not on
  bugs. A race that pass 1 calls a design question gets that out, and no
  other race does.
- No praise, no verdict, no summary of the change.

**Order.** List inline comments by severity: wrong behavior users can hit
first, then design and duplication, then tests, then docs and wording. Put
nits (wording, small naming) together at the end, or in the review body as a
short list if there are several.

**Before printing:**
1. Check coverage: every problem row in the worksheet appears either as a
   comment or under "Not raised" in the Evidence section, with a reason from
   Coverage.
2. Re-check each comment against the code once more; fix or drop any that
   misread it.
3. Edit each comment: cut what doesn't help the author act, remove praise
   and verdicts, and drop any comment that answers its own question.
4. Raise each class of problem once. Name the mechanism that makes the
   code wrong and look for every instance: the same request retried by
   another layer (our retry, the SDK's), the same race in another function
   or command, the same pattern at BASE. Comment on the first instance the
   change adds and name the others in that comment. An instance that exists
   only at BASE is context, not an ask of its own. Don't hold one back for
   a later round. The review body doesn't repeat inline comments; use it
   for cross-cutting asks (missing tests, a design question that spans
   files).
5. If the PR already has reviews, review threads or conversation comments,
   yours or another reviewer's, read the review bodies, the threads and the
   conversation comments now. `gh pr view --comments` prints the review
   bodies and conversation comments but not the threads; read those with
   `gh api --paginate repos/{owner}/{repo}/pulls/<N>/comments`. Drop a
   comment that repeats a point already raised there or that the author
   already answered (verification evidence often lives in a thread, not in
   the description), and add a short one where another reviewer's earlier
   ask was not addressed.
   Your own earlier asks follow the limit in Coverage.
   If an earlier thread of yours asked for a fix and
   the new code shows the same hazard one layer down, your ask was
   incomplete: write one follow-up with every remaining layer, say which
   the design can close, and give your position. Print it under its own
   heading, `### path:LINE (reply to <thread URL>)`, with LINE from
   `TARGET`, since the thread's line may be on an older commit. Don't open
   a new thread per layer.
6. Decide which threads stay open. A thread is open while its point still
   holds at TARGET and nobody has answered it. A reply with a reason the
   maintainers accepted answers it, and so does a commit that fixes it, with
   or without a reply. Bot threads count like any other, and any open
   thread that is a nit gets no step 5 follow-up and is not repeated. A
   point that only an earlier review's body makes has no thread, so it
   cannot be an open thread. Do not repeat it inline. Name it in one body
   line when it still holds at TARGET, is not a nit, and the description
   does not already answer it.

## 5. Output

Print, do not post:

```
## Inline comments

### path/to/file.go:LINE
<comment>

### path/to/file.go:LINE (reply to <thread URL>)
<follow-up from section 4, step 5>

## Review body
<cross-cutting asks and grouped nits, or nothing>
Reviewed at: <full commit id of TARGET>

## Evidence (not for posting)
- path/to/file.go:LINE: <what in the code backs each comment>

Not raised:
- <worksheet row>: <why: wrong on re-check, already handled, documented as intended, or below the re-review bar>

## Worksheet (not for posting)
<the tables from the passes>
```

Use line numbers from `TARGET`. Keep the `Reviewed at:` line even when the
review body is otherwise empty: the next re-review starts from it. Only post
to GitHub if asked.
