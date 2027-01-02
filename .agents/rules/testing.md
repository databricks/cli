---
description: Rules for the testing strategy of this repo
paths:
  - "**/*_test.go"
  - "acceptance/**"
---

# Rules for the testing strategy of this repo

## Choosing a test level

**RULE: For user-visible CLI output and changes to the bundle mutator pipeline, reach for acceptance tests first.** They exercise the full pipeline and capture the exact output the user sees. When the coverage overlaps with an existing test, extend the existing acceptance directory instead of creating a new one. Unit tests are the right tool for pure functions and helpers you can test without mocking the whole world; don't add a unit test that duplicates what an acceptance test already covers (even in a library package) or that wires up a Cobra command or fake CLI context/env to test behavior an acceptance test can run directly.

Interactive terminal behavior (prompts, pickers, spinners, TUIs, anything that needs isatty) is tested with ptytest tapes in acceptance tests: see [acceptance/internal/ptytest/README.md](../../acceptance/internal/ptytest/README.md) for how, and [libs/termemu/README.md](../../libs/termemu/README.md) for the terminal library. Go tests drive a program in process through `libs/termemu/termtest` on a `pipeterm` terminal; for cmdio prompts, `cmdiotest.StartOnPipeterm` sets that up.

**RULE: When coverage needs a real workspace, write an acceptance test and set `Cloud = true` in its `test.toml`.**

**RULE: Do not add setup or mocks to a shared test harness outside your feature's package to make one new command or feature pass.** Exclude the command from the harness (if it falls outside the harness's scope) or fix the command itself; widening shared setup alters every other test.

In unit tests, use `require` for preconditions that make the rest of the test meaningless and `assert` for the rest.

**RULE: In table-driven tests, write each case as a keyed struct literal with one field per line.** With positional fields on one line, a reader has to count columns to tell which value is which, and adding a field means editing every case. Leave out fields that keep their zero value.

```go
{
	name:     "GET succeeds on retry",
	method:   http.MethodGet,
	statuses: []int{500, 200},
	want:     200,
},
```

### Tests that use cmdio

Build the cmdio context with `cmdio.NewTestIO`, `cmdio.NewTestIOWith` or `cmdio.SetupTest`, and declare the streams through `cmdio.TestOptions`.

**RULE: Do not build `cmdio.NewIO` with `FakeTTY` or `FakeTTYReader` in tests outside `libs/cmdio`.** NewIO reads the process environment (NO_COLOR, TERM), so results differ between a laptop and a CI runner.

Assert on plain text. When color is the point, compare against the helper's own output on the same context, for example `cmdio.Bold(ctx, "x")`, after requiring that it differs from `"x"`. Do not guard with `cmdio.SupportsColor(ctx, w)`: it asks whether `w` is a terminal, which a test buffer never is.

## Acceptance tests

Tests live in `acceptance/`, one directory per test, with sources (`script`, `test.toml`, `databricks.yml`, inputs) and generated outputs (`output.txt` and anything starting with `out`). `test.toml` options are documented in `acceptance/internal/config.go` and inherited from parent directories; the effective values that decide where and how a test runs (`Cloud`, `CloudSlow`, `Litebox`, `RunsOnDbr`, `Phase`, `GOOS`, `CloudEnvs`, `EnvMatrix`; see `GenerateMaterializedConfig` in `acceptance/internal/materialized_config.go`) are dumped to `out.test.toml`; for the rest, such as `Badness`, `Env`, `Server` or `Ignore`, read the test's and its parents' `test.toml`. `script.prepare` files from parent directories are prepended to the script.

- Run one test: `go test ./acceptance -run TestAccept/bundle/<path>/<to>/<folder>`. Append `EnvMatrix` values to select a variant: `-run 'TestAccept/.../DMS=true'` (multiple variables appear in alphabetical order).
- Useful flags: `-v`, `-tail` (follow output, needs `-v`), `-logrequests` (log HTTP traffic, needs `-v`).
- Run on cloud: `deco env run -i -n aws-prod-ucws -- <go test command>`.

**RULE: `Cloud = true` adds a cloud run; it never removes the local run.** Every test under `acceptance/` runs locally against the fake server in `libs/testserver`. The `Cloud*` settings (`CloudSlow`, `CloudEnvs`) only narrow the cloud run. What skips a test *locally* is `GOOS`, `RunsOnDbr`, `Litebox` (only when local DMS connection settings are found) and `DATABRICKS_TEST_SELECT_CHANGED`. Since `Cloud` is inherited, read `out.test.toml`, not the leaf `test.toml`, for a test's effective `Cloud` settings.

**RULE: Mark output a test knows is wrong with `Badness`.** When the PR description or a script comment calls a golden's output a bug or a known gap, record it in a `Badness` note, so the bug stays visible until it is fixed. Put the note in the test's or a parent directory's `test.toml` (`Badness` is inherited), or in the script as `# Badness: ...` or `title "Badness: ..."`. Together the notes account for every wrong line in the golden: each cause behind them, and what the right output would be.

**RULE: Cover a behavior in one test directory with `Cloud = true`; never split it across two directories such as `foo` and `foo_cloud`.** Both runs must print the same output. Take values that differ per environment, such as fixtures the test environments provision, from environment variables whose local default matches what the local test server returns (the `libs/testserver` handler, or the test's `[[Server]]` stub where the route isn't modeled), and mask them with `add_repl`. The test environments are managed outside this repo: when one lacks a fixture the test needs, keep the single directory with that fallback and say in the PR description which fixture needs provisioning; don't weaken the test to what the cloud can do today. Precedent: `acceptance/bundle/variables/lookup` (`TEST_SP_DISPLAY_NAME`).

**RULE: Never edit generated output files directly; regenerate them with `-update` (or `./task test-update`).** Exception: a predictable mass string replacement that is much cheaper than re-running the suite. After regenerating, run `./task fmt` and `./task lint`; if they modify files in `acceptance/`, fix the source and regenerate.

**RULE: All `EnvMatrix` variants must produce identical output files**, unless the test sets `EnvVaryOutput`. Do not run `-update` while variants diverge: the last variant overwrites the others. Instead, `-update` a single variant you consider correct and debug why the other differs. `EnvMatrix.<VAR> = []` removes an inherited matrix variable. To opt a bundle test out of the DMS run, set `EnvMatrix.DMS = [""]`, not `[]`: `[""]` runs it once, with recording off, while a test with no `DMS` variable also runs in CI's `directdms` cell (`ENVFILTER=DMS=true`).

**RULE: In `test.toml`, write map-valued settings (`Env`, `EnvMatrix`, `EnvMatrixExclude`, `EnvRepl`, `GOOS`, `CloudEnvs`, `Fixtures`) in dotted form at the top, never under a table header.** Under `[EnvMatrix]`, every following key — including a top-level one like `Ignore` after a blank line — belongs to that table. `[[Repls]]` and `[[Server]]` keep the header form; put dotted keys above the first such header.

```toml
EnvMatrix.READPLAN = ["", "1"]
Ignore = ["databricks.yml"]
```

**RULE: Commit static test inputs into the test directory instead of creating them in `script`.** Add other artifacts the test creates to `Ignore` in `test.toml` (`.databricks` and `.gitignore` are already removed by `acceptance/script.cleanup`). Put common `test.toml` options in a parent directory. `databricks.yml` is a static input unless it references environment variables the config does not expand, such as `$UNIQUE_NAME` or `$NODE_TYPE_ID`. A local-only test (`Cloud = false` in `out.test.toml`) needs no unique names, so if that was the only reason, it commits `databricks.yml` as is. The exception is `bundle/dms`: those tests also run against DMS in Litebox, where all tests share one identity and their bundle roots, so they keep `$UNIQUE_NAME` in the bundle name. Otherwise commit one `databricks.yml.tmpl` and run `envsubst < databricks.yml.tmpl > databricks.yml` once at the start. The helper replaces every `$VAR` and `${VAR}` it finds, unset ones with an empty string; to keep a shell reference such as `$HOME` as is, name the variables to replace, like GNU envsubst: `envsubst '$UNIQUE_NAME' < databricks.yml.tmpl > databricks.yml`. Bundle references such as `${resources.jobs.x.id}` are not touched.

**RULE: When a test changes its config between steps, edit `databricks.yml` in place instead of committing a second copy of it (`databricks.yml.after.tmpl` and the like).** Mark the lines that change in `databricks.yml`, so a reader sees there what the test does to it later. Tag lines to remove with a trailing comment and drop them with `grep -v`; write lines to add commented out behind a marker and remove the marker with `update_file.py`. `./task fmt` re-indents a commented-out block that ends its mapping, which nests it under the previous key, so put it right before a sibling key at the same indentation. `grep -v` doesn't fail when its pattern matches nothing, so the output after the step must show the change, for example the plan's delete line. To change a single value, `update_file.py databricks.yml OLD NEW` alone is enough; it replaces every occurrence of `OLD`, so pick a string that appears once.

```yaml
    alpha:
      name: alpha
    #ADD_GAMMA#gamma:
    #ADD_GAMMA#  name: gamma
    beta: # REMOVE_BETA
      name: beta # REMOVE_BETA
```

```bash
grep -v REMOVE_BETA databricks.yml > tmp.yml && mv tmp.yml databricks.yml
update_file.py databricks.yml '#ADD_GAMMA#' ''
```

**RULE: On Windows, Git Bash converts a leading-`/` argument (e.g. `/api/2.0/...`) into a Windows path.** Disable it per command: `MSYS_NO_PATHCONV=1 $CLI api get /api/2.0/...`; quoting does not help. Do not set `Env.MSYS_NO_PATHCONV = "1"` test-wide if the script runs any `acceptance/bin/*.py` helper — the helpers rely on the conversion.

### Script helpers

`acceptance/script.prepare` defines helpers available in every `script`; see it for the full list (`withdir`, `git-repo-init`, `uuid`, `sethome`, `venv_activate`, `as-test-sp`, `readplanarg`, `envsubst`, `unset_ci_env`, ...).

**RULE: Wrap commands whose invocation should appear in `output.txt` with `trace`**, and label phases of a long script with `title "TEXT"`.

**RULE: Assert every expected failure with `musterr CMD`; run commands expected to succeed without a wrapper.** Not `! cmd` as a statement (passes silently on success). Use `cmd || true` only for best-effort cleanup inside cleanup functions and EXIT traps, or where the exit code legitimately differs (e.g. local test server vs. cloud) and the next command asserts on the output; say why in a comment. `musterr` does not print the exit code; only when the exact code is what the test checks (a killed process, a passed-through script exit code), print it on the next line with `printf '\nExit code: %s\n' "$MUSTERR_EXIT_CODE"`.

**RULE: Use the `acceptance/bin/` helpers (on `PATH` during tests) instead of inline `jq`/`grep` pipelines.**

- `contains.py SUBSTR [!SUBSTR_NOT]`: passthrough filter asserting substrings are present (or absent).
- `print_requests.py //path [^//exclude] [--get] [--sort] [--unique] [--oneline] [--keep]`: print recorded requests (needs `RecordRequests = true`). Excludes GET unless `--get`; clears `out.requests.txt` unless `--keep` (don't `--keep` if another call follows: it double-prints).
- `replace_ids.py [-t TARGET]`, `read_id.py [-t TARGET] NAME...`: add `[NAME_ID]` replacements for resource IDs from state.
- `add_repl VALUE REPLACEMENT`: add a custom output replacement. Don't write `$ACC_REPLS` directly.
- `update_file.py FILENAME OLD NEW`, `find.py REGEX [--expect N]`, `diff.py A B` (diff with replacements applied), `print_state.py`, `edit_resource.py TYPE ID < script.py`, `gron.py` (flatten JSON; prefer `gron.py | grep field` over `jq` paths for single values).
- `plan_filter.py [RESOURCE_KEY]`: filter `bundle plan -o json` for a golden, dropping `remote_state` and the deployment stamp.

**RULE: Filter recorded requests with `print_requests.py`, never with a hand-written `jq 'select(...)' out.requests.txt` pipeline or a local shell function that reimplements it.** Use `jq` on `out.requests.txt` only for what `print_requests.py` can't express, such as filtering on request body content.

**RULE: Record whole plan entries with `plan_filter.py` unless the test asserts on `remote_state` itself.** `remote_state` is the backend's GET payload and breaks goldens on unrelated backend changes.

**RULE: When printing an API GET response into `output.txt`, project it to an allow-list of the fields the test asserts.** Never dump the full payload or `jq 'del(...)'` today's volatile fields: the backend keeps adding fields and cloud runs break. Define a `<resource>_fields()` helper with `jq` in the directory's `script.prepare` (precedent: `acceptance/bundle/resources/postgres_*/script.prepare`); append `| with_entries(select(.value != null))` to drop optional fields. Exception: a case under `acceptance/sdkgo/` prints the full output of the command it tests, since it compares the bytes each Go SDK prints, which a `jq` projection re-serializes; it still projects any other GET it prints, such as a check after an edit. The exception holds only while the case's `out.test.toml` has `Cloud = false`: with `Cloud = true`, it projects its output like any other test.

**RULE: Route noisy or non-deterministic output to `LOG.<name>` instead of `output.txt` or `/dev/null`.** `LOG.*` files are shown under `go test -v` but excluded from the diff (see `acceptance/selftest/log/`).

### Test server

**RULE: Model API behavior in `libs/testserver/`, not in per-test `[[Server]]` response stubs.** When a test needs the fake server to validate input or return an error (404 on a missing parent, 409 on a duplicate, ...), extend the stateful handler so every test sees the real contract. Reserve `[[Server]]` for routes the testserver does not model at all and for responses a stateful handler can't express (for transient faults and disconnects, prefer the `fault.py` / kill helpers).

### Template tests

**RULE: Materialized templates under `acceptance/bundle/templates` are generated from `libs/template/templates/`.** Regenerate with `./task test-update-templates`; fix lint or format issues in the template source, not the output.
