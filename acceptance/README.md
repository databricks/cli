Acceptance tests are blackbox tests that are run against compiled binary.

## Where tests run

**Every test runs locally**, against a "fake" HTTP server pretending to be Databricks API (`libs/testserver`). This is what `./task test` does and it covers the whole `acceptance` tree.

A test can *additionally* opt into running against a real workspace by setting `Cloud = true` in its `test.toml`. That is an extra run, not a different one: `Cloud = true` never means "this test does not run locally". Related settings:

- `CloudSlow = true` only narrows a `Cloud = true` test: its cloud run is skipped when `-short` is passed. On its own (without `Cloud = true`) it does not enable the cloud run.
- `CloudEnvs` only narrows the cloud run further. It is ignored locally.
- `RunsOnDbr` only applies to DBR runs (`-workspace-tmp-dir`, see `acceptance/dbr_test.go`). There, cloud runs are opt-in (`RunsOnDbr = true`) and local runs are opt-out (`RunsOnDbr = false`).
- `Cloud` is inherited from parent `test.toml` files, so a whole subtree can be opted in at once. The root `acceptance/test.toml` defaults it to `Cloud = false`, i.e. local only.
- Each test's effective settings are visible in its generated `out.test.toml`. A PR that changes them gets a comment that groups the changes (`.github/workflows/test-config-report.yml`); `go run ./acceptance/internal/configdiff/cmd dump` prints them for every test.

The cloud run is keyed off `CLOUD_ENV`; see `getSkipReason` in `acceptance/acceptance_test.go` for the exact gating. What skips a test *locally* is a different set of settings entirely: `GOOS`, `RunsOnDbr`, `Litebox` (only when local DMS connection settings are found), and `DATABRICKS_TEST_SELECT_CHANGED` (used by cloud PR runs to cover only the tests the branch touches).

To run tests against a real workspace: `deco env run -i -n aws-prod-ucws -- <go test command>` (requires the `deco` tool and access to a test env).

On a pull request, the cloud run covers only the tests the branch changed or names (next section), and the tests that subscribe to a fixture whose `Sources` changed (`acceptance/fixtures/README.md`). When that leaves it nothing to run, it is not started and the `Integration Tests` check passes right away. `tools/testmask` decides: the run starts if the branch changes a test enabled for cloud or an invariant config, names tests, or changes what the run itself goes through (`.github/workflows/push.yml`, `Taskfile.yml`, `tools/testrunner`, Go code under `acceptance/` outside the tests, which includes the fixtures, and `python/databricks/`, which the wheel fixture builds).

### Running named tests on a PR

PR runs select only the tests the branch changed. To run more, name them in the **last** commit message of the PR, each line starting with a cloud prefix and listing one or more whitespace-separated test names:

```
empty commit to run tests

aws: TestAccept/bundle/resources/jobs
cloud: TestAccept/bundle/resources/pipelines TestAccept/cmd/fs/cp/file-to-file
gcp: TestAccept/bundle/validate/enum/DMS=true
```

- `aws:`, `azure:`, `gcp:` run the test on that cloud only; `cloud:` runs it on every cloud. Prefixes are lowercase and must start the line (surrounding whitespace is ignored). Lines with any other prefix are ignored. A line with a word that does not start with `Test` is not read either (so `aws: fix flaky TestAccept retries` is prose, not a request to run the suite), and is logged as a warning, as is ``aws: `TestAccept/x` ``.
- Every named test is also selected for the local (testserver) runs, whatever its prefix.
- `TestAccept/<path>` selects every test dir that is `<path>` or under `<path>/`, with all its variants. `TestAccept/<dir>/KEY=value[/KEY=value...]` selects only the matching variants of test dir `<dir>`, as `go test` names them; each `KEY=value` must be in one of the dir's variants (per its `out.test.toml`). `TestAccept` alone selects every test it runs, as `go test -run TestAccept` does. The invariant suites run in `TestInvariant` and are named the same way, by suite: `TestInvariant/no_drift/DMS=/INPUT_CONFIG=job.yml.tmpl`, and `TestInvariant` alone selects every suite. Their old names, `TestAccept/bundle/invariant/<suite>/...`, still select them; a bare `TestAccept` or `TestAccept/bundle` does not. A name that matches no acceptance test (including non-acceptance test names) is logged as a warning and otherwise ignored.
- The named tests are added to the changed-test selection (`DATABRICKS_TEST_SELECT_CHANGED`, used by the PR cloud run and `./task local-select`) and to the windows/macOS PR subset (`TESTS_SELECT_SUBSET_PCT`), without counting toward their limits. Runs with neither selection (Linux PR cell, nightly) do not read the commit message: they run every test.
- On cloud, a named test still needs `Cloud = true` (and a matching `CloudEnvs`), but it runs even if it is `CloudSlow` when it is named by its own dir or variant name (naming any variant of a dir lifts this for the dir). A path above the dir (or a bare `TestAccept`) does not lift `CloudSlow`, so a whole subtree stays within the PR run's `-short` budget.
- On pull requests, such a line makes `tools/testmask` select the tests and the cloud run even if the changed files alone would not. The merge queue ignores it.
- On the merge commit GitHub creates for a PR (`refs/pull/N/merge`), the message of the PR's head commit is used. The parser is in `acceptance/internal/selection/commit.go`.
- To see what a commit message selects without running the suite: `go run ./acceptance/internal/selection/cmd [-cloud aws|azure|gcp]` prints the named tests and the warnings after the changed ones.

## Authoring

To author a test,
 - Add a new directory under `acceptance`. Any level of nesting is supported.
 - Add `databricks.yml` there.
 - Add `script` with commands to run, e.g. `$CLI bundle validate`. The test case is recognized by presence of `script`.

The test runner will run script and capture output and compare it with `output.txt` file in the same directory.

In order to write `output.txt` for the first time or overwrite it with the current output pass -update flag to go test.

The scripts are run with `bash -e` so any errors will be propagated. They are captured in `output.txt` by appending `Exit code: N` line at the end.

For more complex tests one can also use:
- `musterr` helper: runs the command and fails the test if it *succeeds*, also inside a pipeline (scripts run with `pipefail`); on the expected failure the script continues. Use it for every command that must error; commands expected to succeed run without a wrapper. The exit code is saved in `MUSTERR_EXIT_CODE` (not set in a subshell); print it only when the exact code is what the test checks: `printf '\nExit code: %s\n' "$MUSTERR_EXIT_CODE"`.
- `cmd || true` is only for best-effort cleanup (inside cleanup functions and EXIT traps), or where the exit code legitimately differs (e.g. local test server vs. cloud) and the next command asserts on the output, with a comment saying why.
- `trace` helper: prints the command before running it, as a `>>> ` header with the whole line as written (pipeline and comments included) and its variables expanded. `trace` must be the first word on its line (`trace musterr $CLI ...`, `trace VAR=value $CLI ...`); the runner rejects it anywhere else. The header goes to the test output, never into a pipe or a redirected file. Limits: the runner does not see trace calls inside a function that a traced line runs, so both headers print; heredoc bodies are data and are never rewritten (one under an empty quoted delimiter, `<<''`, ends at the first empty line); it rejects an ANSI-quoted heredoc delimiter (`<<$'EOF'`), the word `trace` as an unquoted argument followed by more words (`trace grep trace f`, quote it instead; a trailing `trace grep x trace` is accepted), and any traced background job, even one followed by `wait`.
- `title` helper: prints a `=== <text>` section header to label a phase of the script.
- custom output files: redirect output to custom file (it must start with `out`), e.g. `$CLI bundle validate > out.txt 2> out.error.txt`.

The complete set of shell helpers (the above plus `withdir`, `git-repo-init`, `uuid`, `sethome`, and others) is defined in `acceptance/script.prepare`.

Any file starting with "LOG" will be logged to test log (visible with go test -v).

See [selftest](./selftest) for more examples.

A test that needs a built or downloaded artifact, such as the databricks-bundles wheel or an old CLI release, subscribes to a fixture in `test.toml` (`Fixtures.wheel = true`). See [fixtures](./fixtures/README.md).

## Terminal (PTY) tests

Use `ptytest` when the output depends on what is on screen: prompts, pickers, consent cards, Ctrl-C and Esc, or a program that behaves differently on a terminal. Use a plain `$CLI ...` line when stdout is enough.

- How to write and change these tests, design, principles and flags: [internal/ptytest/README.md](./internal/ptytest/README.md). Tape grammar: [libs/termemu/tape/doc.go](../libs/termemu/tape/doc.go).

Harness behavior:

- Replacements apply to the output after the run, as for every test. ptytest prints the screen as the program drew it, so a `wait` matches the raw value and the golden shows its placeholder. Distinct values are numbered in order of first appearance across `output.txt`. A machine-specific value that crosses a row break is not replaced, so give the terminal enough columns with `Env.PTYTEST_SIZE` in `test.toml` or `--size`.
- A test that runs `ptytest` sets `Fixtures.ptytest = true` in `test.toml`, which builds it and puts it on `PATH`.
- A test that needs a terminal sets `GOOS.windows = false` in `test.toml`, which `getSkipReason` honors on Windows. `-forcerun` bypasses it.
- Under `-inprocess`, a script that runs `ptytest` is skipped with a reason (`inprocessSkipReason` in `acceptance/acceptance_test.go`). The in-process CLI has no terminal, and `$CLI` is `callserver.py` in that mode, a stand-in rather than the binary. `-forcerun` runs it anyway.

## Benchmarks

Benchmarks are regular acceptance test that log measurements in certain format. The output can be fed to `tools/bench_parse.py` to print a summary table.

Test runner recognizes benchmark as having "benchmark" anywhere in the path. For these tests parallel execution is disabled if and only if BENCHMARK\_PARAMS variable is set.

The benchmarks make use of two scripts:

- `gen_config.py —jobs N` to generate a config with N jobs
- `benchmark.py` command to run command a few times and log the time measurements.

The default number of runs in benchmark.py depends on BENCHMARK\_PARAMS variable. If it’s set, the default number is 5. Otherwise it is 1.

## Fault injection

Fault mode checks that the CLI and the tests survive a single backend error. With `-faultcount N`, each test that passes runs again `N` times, as subtests `fault_1` to `fault_N`, each time with one request failed, and must produce the same outputs:

```sh
go test ./acceptance -run TestAccept/bundle/deploy -faultcount 3
go test ./acceptance -run TestAccept/bundle/deploy/empty-bundle -faultcount all   # every request with every kind
go test ./acceptance -faultcountchanged 10                                       # only the tests this branch changes
```

A fault is an HTTP status (429, 500, 502, 503, 504), a 5xx after the backend applied the request (`500-after`, `502-after`, `503-after`, `504-after`), a connection reset before or after the request is applied, or a truncated response body. The CLI should retry the failed request. Retry warnings are suppressed by `SuppressLines.warn_retry`, and the failed attempt is dropped from `out.requests.txt`.

The faults are drawn from the requests of the test's clean run, named by method, path and the query values that name the object (`path`, `name`, `id`, `*_id`, `*_name`), with the test's replacements applied, e.g. `GET /api/2.0/workspace/get-status?path=/Workspace/Users/[USERNAME]/.bundle/x/files #3`. The draw depends on `-faultseed` (default: the current git commit) and the test name, not on the order of the requests. Each fault run logs its fault and a command that reruns exactly that fault with `-fault`, e.g. `-fault 'GET /api/2.0/workspace/get-status?path=/Workspace/Users/[USERNAME]/.bundle/x/files #3 504'`. A `-fault` that matches no request fails the test, so a rerun can't pass without reproducing the fault.

CI does not run fault mode yet. A later change will turn it on through `TESTS_FAULT_COUNT`, `TESTS_FAULT_COUNT_CHANGED` and `TESTS_FAULT_SEED`, the env defaults of `-faultcount`, `-faultcountchanged` and `-faultseed`. With `-faultcountchanged`, only the first 50 changed tests the selection keeps get fault runs (the log counts the rest), and tests named in the last commit message for a cloud run get none. Each failing fault run logs a rerun command that ends in `/^fault_1$`, so it leaves out the test dirs nested in the failing one.

`TestInvariant` takes part too: each variant of the invariant suites runs again with one request failed and must pass the same way (see `bundle/invariant/DESIGN.md`).

Tests on the shared testserver are told apart by their token, so their requests without one, such as host metadata or OAuth endpoints, are never failed. Tests with a testserver of their own (`[[Server]]` stubs or `RecordRequests`) can have any request failed.

A test opts out with `FaultInjection = false` in its `test.toml`, e.g. when it pins the exact sequence of requests. Tests that set `SuppressLines.warn_retry = ""`, tests that kill, fail or interleave requests themselves (`kill_after.py`, `fault.py`, `hook.py`), and tests whose scripts run `ptytest` to render a terminal, are left out too. `FaultSkip = ["GET /api/2.0/bundle/enrollments:check"]` keeps a request from being failed; `*` matches within a path segment and `**` across segments, and an entry without a query (`?path=...`) covers the request with any query. An entry that is not `METHOD /path` fails the test. An entry can end with a kind or a pattern of kinds, e.g. `"POST /api/2.2/jobs/runs/submit *-after"`, for a write the CLI rightly reports instead of repeating, so it still gets the faults it should survive. Tests that only drive generated commands (`sdkgo/`, `workspace/` and some folders of `cmd/workspace/`) skip the 500, 502, 504 and `*-after` faults on writes: the Go SDK does not repeat most writes after a 500, 502 or 504, and it repeats them after a 503 or a reset even when the backend already applied them (a create can run twice), and a generated command cannot tell which happened. Since a repeated delete takes "not found" as done, a test that expects a delete to fail with a 404 also skips 503 and reset on it; `sdkgo/` does that for every DELETE, as many of its tests delete a missing object. Test helpers that are not the CLI under test send the `X-Databricks-Test-No-Fault` header, and their requests are never failed. See `acceptance/internal/request_fault.go`.

## Running acceptance tests on Windows

To run the acceptance tests from a terminal on Windows (eg. Git Bash from VS Code),
you need to install a few prerequisites and optionally make user policy changes.

These steps were verified to work with a Windows 11 VM running on Parallels.

### Install Chocolatey

Run "PowerShell" as administrator and follow the [Chocolatey installation instructions][choco].

[choco]: https://chocolatey.org/install#individual

Confirm it is installed correctly:
```pwsh
PS C:\WINDOWS\system32> choco --version
2.5.1
```

### Tools

Install the following tools:
```pwsh
choco install -y vscode
choco install -y git
choco install -y make
choco install -y jq
choco install -y python3
choco install -y uv
choco install -y go
choco install -y nodejs
```

### Shim for `python3.exe`

The default Python installation only installs `python.exe` and not `python3.exe`.

We rely on calling `python3` in acceptance tests (shebangs in scripts and elsewhere).

To install `python3` and `pip3` shims for the install, run PowerShell as administrator and execute the following:
```pwsh
# Refresh first to pick up Python 3 installed in the previous step.
refreshenv

# Optional: python3, only if python.exe exists
$python3Exists = $false
try {
  $py = (Get-Command python.exe -ErrorAction Stop).Source
  $python3Exists = $true
  & "$env:ChocolateyInstall\tools\shimgen.exe" `
    --output "$env:ChocolateyInstall\bin\python3.exe" `
    --path   $py
} catch {
  Write-Host "python.exe not found, skipping python3 shim creation."
}

# Optional: pip3, too, but only if pip.exe exists
$pipExists = $false
try {
  $pip = (Get-Command pip.exe -ErrorAction Stop).Source
  $pipExists = $true
  & "$env:ChocolateyInstall\tools\shimgen.exe" `
    --output "$env:ChocolateyInstall\bin\pip3.exe" `
    --path   $pip
} catch {
  Write-Host "pip.exe not found, skipping pip3 shim creation."
}

# Refresh to pick up the shims.
refreshenv

# Check python3 version only if python3 shim was created
if ($python3Exists) {
  try {
    python3 --version
  } catch {
    Write-Host "python3 not found or not working. Please check your installation."
  }
} else {
  Write-Host "python3 not available."
}

# Check pip3 version only if pip3 shim was created
if ($pipExists) {
  try {
    pip3 --version
  } catch {
    Write-Host "pip3 not found or not working. Please check your installation."
  }
} else {
  Write-Host "pip3 not available."
}
```

### Enable symlink creation

You need to be able to create symlinks.
If you're not an administrator user, enable this by following these steps:

* Press Win+R, type `secpol.msc`, press Enter.
* Go to Local Policies → User Rights Assignment.
* Find "Create symbolic links".
* Add your username to the list.
* Reboot.

### Enable long path support (up to ~32,767 characters)

Some acceptance tests fail if this is not enabled because their paths
exceed the default maximum total length of 260 characters.

* Press Win+R, type `gpedit.msc`, press Enter.
* Go to Computer Configuration → Administrative Templates → System → Filesystem → Enable Win32 long paths.
* Enable the setting.
* Reboot.

### Disable Microsoft Defender

The tests frequently create and remove temporary directories.
Sometimes, Microsoft Defender locks a file (such as an executable) during deletion,
which can cause errors and test failures.

* Press Win+R, type `gpedit.msc`, press Enter.
* Go to Computer Configuration → Administrative Templates → Windows Components → Microsoft Defender Antivirus → Turn off Microsoft Defender Antivirus.
* Enable the setting.
* Reboot.
