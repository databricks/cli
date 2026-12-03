# Command-level parity suite

`TestCommandParity` runs every generated command that `.codegen/sdk-go-coverage.txt` marks `modular` and that has a modular branch once with `DATABRICKS_CLI_GO_SDK=legacy` and once with `DATABRICKS_CLI_GO_SDK=modular`, in this process, against a recording `httptest` server. cligen generates the branch, which calls `sdkgo.UseModular`, only for the groups on its allowlist, and the suite finds those groups in the generated code under `cmd/`; it logs how many modular commands wait for their group to join the allowlist. It fails when the two runs differ in the requests, stdout, stderr or exit code, unless `internal/sdkgoparity/known_differences.json` lists the difference, and it fails on an entry that no longer matches a difference. The migration contract is `deco/oss/docs/cli-go-sdk-migration/ROADMAP.md` in databricks-eng/universe.

Run it with `go test ./internal/cmdparity/`. The `TestHarness*` tests check the suite itself on `cluster-policies` with the legacy SDK on both sides.

## Inputs and responses

The suite reads `.codegen/cli.json` at test time. Each command's `cli_v1` schemas list the fields to set, and the classic SDK's Go types give each field's type, which the schemas leave out. Strings are JSON string literals such as `"\"name-value\""`, int64 values are 2^53+1, enums take their first value, lists of scalars and maps have two entries, and timestamps, durations and field masks have fixed values.

| Case | Input | Server response |
| --- | --- | --- |
| `flags` | Every flag of the command, with the required positional arguments, `-o json` | Every field of the response set |
| `flags-text` | The same, `-o text` | The same |
| `json` | A `--json` body with every field set, with the positional arguments that cligen allows with `--json` | The same |
| `error-404` | The input of `flags`, as a command can fill an unset field with a random value | `404 RESOURCE_DOES_NOT_EXIST` |
| `error-400` | The same | `400 INVALID_PARAMETER_VALUE` with `ErrorInfo`, `BadRequest` and `RequestInfo` details |
| `pagination` | The positional arguments, for a method paginated by token or offset | Two pages: the first with `next_page_token`, the second without |

A command whose required positional argument is a message, a list or a map, or that must have `--json`, gets the `--json` body in every case. The `json` and `pagination` cases pass `--no-wait` to a command that has it, and the other cases set it with every other flag. Each run has to reach the API through the SDK it selected, which the User-Agent's SDK segment shows, and each case other than the error cases has to succeed, so a run that stops before a request can't pass.

The requests compare by method, path and query as sent, every header and the body. The User-Agent compares by its first segment and the set of the others, without the segments that name an SDK, and with `cmd-exec-id` by its format. `traceparent` compares by its format and flags, without its random IDs.

## Known differences

Each entry of `internal/sdkgoparity/known_differences.json` that this suite checks has a `command`, such as `"cluster-policies get"`, and a `case` from the table above. `part` lists any of `request`, `stdout`, `stderr` and `exit_code`, and a part of a case has at most one entry, which describes every difference in it. `difference` says how they differ, `root_cause` names the file and behavior that cause it, `fix` says what fixes it, and `accepted` is whether the owner accepted it. `expected` maps each listed part to the exact diff that the suite prints for it, which the entry then requires, so another difference in the same part fails; an entry without it allows any difference in its parts. The suite prints the `expected` member to paste for an unlisted or changed difference. The rendered requests mask what the machine decides, such as the recorder's port and the versions in the User-Agent, so the diffs are the same everywhere. Entries keyed by `method` belong to the SDK-level wire report in `internal/sdkgoparity`.

## Commands that need a case tweak before they opt in

On the legacy SDK, every case of every generated command reaches the API and succeeds, except for these. Each opt-in task adjusts the cases of its own groups.

| Command | What the cases need |
| --- | --- |
| Commands that start a long-running operation, such as `postgres create-branch` | The suite returns an error for the operation types, which have no synthesized response yet. They need the operation and its polling responses. |
| `account billable-usage download`, `genie download-message-attachment-visualization`, `serving-endpoints export-metrics`, `serving-endpoints get-open-api`, `serving-endpoints http-request` | Their responses are byte streams, which the suite doesn't synthesize. |
| `apps create`, `apps deploy`, `apps update` | Their RunE rejects `--source-code-path` together with the `--git-*` flags, so the cases that set every flag need one or the other. |
| `secrets put-secret` | Its RunE rejects `--bytes-value` together with `--string-value`, so the cases that set every flag need one or the other. |
| `clusters list` | Its override adds `--cluster-sources`, a list flag that the suite has no value for. |
| `workspace export` | It decodes the response's `content` as base64, which a synthesized string isn't. |
| `jobs list` | With `--expand-tasks`, it gets each job that has more tasks, so the server needs a `jobs get` response next to the list pages. |
| `pipelines stop` | The CLI's `pipelines` command reads a bundle for it, so it needs one in the working directory. |
| The generated `sandbox` commands | The CLI's hand-written `sandbox` command replaces the generated group, so none of them runs. |
