# Load records with `databricks zerobus ingest`

`databricks zerobus ingest TABLE` loads JSON records into a Unity Catalog
table through Zerobus, with no SQL warehouse, cluster or Volume. TABLE is the
full table name, `catalog.schema.table`, for example `main.default.events`.

## Setup

The command supports only OAuth machine-to-machine (M2M) profiles for now.
Write a profile for a service principal by hand in `~/.databrickscfg`:

```
[SERVICE_PRINCIPAL]
host             = https://<workspace-url>
client_id        = <client-id>
client_secret    = <client-secret>
zerobus_endpoint = https://<workspace-id>.zerobus.<region>.<cloud domain>
```

The Zerobus endpoint is required. Its host starts with the numeric workspace
ID, then the region. To find the workspace ID and region of your workspace,
see https://github.com/databricks/zerobus-sdk/blob/purego/v0.2.0/README.md#1-connection-urls-and-workspace-id

The service principal needs USE CATALOG, USE SCHEMA, SELECT and MODIFY on the
table. Ask the table owner to grant them.

Select the profile with `--profile SERVICE_PRINCIPAL`, or let the usual
profile selection pick it. In a bundle directory, pass `--profile`.
`DATABRICKS_HOST` behaves as in other commands. User logins
(`databricks auth login`) are not supported yet. A client ID or secret from
`DATABRICKS_CLIENT_ID` or `DATABRICKS_CLIENT_SECRET` stops the command
(exit 11). With `--profile`, the profile's values win over these variables; if
the profile lacks the value, a variable that sets it stops the command too
(exit 11).

The command mints a table-scoped OAuth token with the client-credentials
grant. The table-scoped token is cached with the CLI's login tokens, in the OS
keyring or `~/.databricks/token-cache.json`, according to the token storage
setting. The default can fall back to the file if the keyring is unavailable.
The token is reused for the same workspace, service principal and table even
after a secret change, until it is about to expire (typically up to about
1 hour). To remove it, delete its `zerobus|v1|` entry by hand from the
`databricks-cli` keyring or the file.

## Examples

Inline records:

```sh
databricks zerobus ingest main.default.events --records '{"id": 1, "name": "alice"}' -p SERVICE_PRINCIPAL
```

A file with one JSON object per line (`.jsonl` or `.ndjson`):

```sh
databricks zerobus ingest main.default.events --path events.jsonl -p SERVICE_PRINCIPAL
```

A file that holds one JSON array (`.json`):

```sh
databricks zerobus ingest main.default.events --path events.json -p SERVICE_PRINCIPAL
```

Each record must be a JSON object. The command sends records unchanged, and the
server validates them against the table schema.

Input as a JSON array:

```json
[{"id": 1, "name": "alice"}, {"id": 2, "name": "bob"}]
```

Input as JSON Lines, one object per line:

```
{"id": 1, "name": "alice"}
{"id": 2, "name": "bob"}
```

To read records from stdin, omit both `--records` and `--path`.
The command reads stdin until EOF:

```sh
cat events.jsonl | databricks zerobus ingest main.default.events -p SERVICE_PRINCIPAL
```

`--path` takes one file; folders are not supported yet.
Use `--path ./- --format json` to read a file named `-`.
With `--path`, the file must have a `.json`, `.jsonl` or `.ndjson` extension.
The extension only selects which files are accepted. The command reads a JSON
array or JSON Lines from the content, in all files, inline records and stdin.
For another extension, set `--format json` (the only supported value):

```sh
databricks zerobus ingest main.default.events --path events.data --format json -p SERVICE_PRINCIPAL
```

A leading UTF-8 BOM is skipped. Give --path, --records and --format once each.

Print the result as JSON:

```sh
databricks zerobus ingest main.default.events --path events.jsonl -p SERVICE_PRINCIPAL --output json
```

Act on the exit code in a script:

```sh
databricks zerobus ingest main.default.events --path events.jsonl -p SERVICE_PRINCIPAL
code=$?
case $code in
  0)  echo "all records written" ;;
  16) echo "check each batch error before sending records again" ;;
  17) echo "service unavailable: check the table before you run again" ;;
  12) echo "fix the client ID or secret of the service principal" ;;
  13) echo "check the table name and the grants of the service principal" ;;
  *)  echo "exit code $code: read the message before you run again" ;;
esac
exit $code
```

Exit 1 can also follow a full write, when printing the result fails.

## Delivery

The records are sent with the Zerobus SDK unary client. They are packed into
batches of up to about 10 MB and sent one after another. Each batch lands
completely or not at all, so input up to 10 MB is all-or-nothing.

The SDK retries retryable failures, such as a timeout. A batch that is
retried after a timeout or a lost connection can be written more than once, so
delivery is at-least-once. Each attempt can take up to 60 seconds, so the command prints
a line on stderr for each retry. 5 attempts is the most; a second auth
rejection stops the retries.

```
batch 2 of 3: attempt 2 of 5
```

If two attempts may have written the batch, the batch may be in the table
more than once. This can happen even if the retried batch fails. The command
warns on stderr and reports the batch's record range. The `maybe_duplicated`
list has one range per batch that may have been written more than once. These
ranges are not merged. A batch lands whole, so check one identifiable record per
range:

```
Warning: records 1001-2000 (batch 2) may be in the table more than once: the batch was retried after an attempt that may have written it. Check the table for duplicates.
```

After a batch fails with code 15, the command tries the next batch. After two
batches in a row fail with code 17, it stops. It also stops after any other
failure, including 12, 13, 14 and a stop signal. Later batches are not sent,
and the resend step of the stopping batch's line names them too. Records are
numbered from 1 in input order; this is not the line number.

For multi-batch input, the command prints a line for each failed batch, then a
summary. For example, batch 2 can fail while batches 1 and 3 are written. This
example omits retry lines and the duplicate warning:

```
Error: batch 2 of 3 (records 3-4) failed (exit 17): the Zerobus service stayed unavailable; outcome unknown, so those records may or may not have been written. Wait a few minutes. Check the table for records 3-4, then send only those again if missing.

Error: 2 of 3 batches written; failed: batch 2 (17)
```

A rejected batch was not written. If the outcome is unknown, check the table
before sending its records again. Send not-sent records separately. Do not
send the whole input again: this can duplicate written records. For single-batch
input, the command prints one error instead of per-batch lines and a summary.
Run the command with `--debug` to see the underlying error.

The command exits 16 if at least one batch was written and another failed or was
not sent. If no batch was written, it exits with the shared failure code, or 16
if the failed batches have different codes. A stop signal is an exception: the
error keeps the signal's exit code even after a written batch.

Ctrl-C, SIGTERM (a canceled CI job, `timeout`) or the terminal closing stops the
write. For multi-batch input, the in-flight batch has an unknown outcome; later
batches were not sent. The command then ends by the signal, so a shell loop
stops too: the shell shows 130 for Ctrl-C, 143 for SIGTERM and 129 for SIGHUP
(on Windows, always 130). A second signal stops the command at once, without the
message.

## Output

On success, the command prints one line:

```
Ingested 500 records (42310 bytes) into main.default.events in 1 batch in 120 ms.
```

With `--output json`, it prints the same result as JSON. If a batch may be
written more than once, the result also has `maybe_duplicated`, a list of
`[first, last]` record ranges; it is left out when it is empty. For example:

```json
{
  "table": "main.default.events",
  "records": 500,
  "bytes": 42310,
  "batches": 1,
  "ingest_ms": 120,
  "maybe_duplicated": [[1, 500]]
}
```

## JSON errors

With `--output json`, errors that the command reports, including argument
errors such as a missing table name or both `--records` and `--path`, are
printed to stdout as a JSON object with the exit code. Unknown flags are
printed as text. Retry lines, warnings and batch error lines go to stderr.

`message` is for people and can change. Scripts can use `exit_code`, `records`
and `batches`.

`records` lists the 1-based inclusive record ranges `[first, last]` that were
`written`, that `failed` and that were `not_sent`, for one batch or many. In
these three lists, ranges of one kind that follow each other are merged, and an
empty list is omitted. Records are numbered from 1 in input order; this is not
the line number. A failure before the records are read (an argument, profile
or parse error) has no `records`. A failure before any batch is sent (the size
or UTF-8 check, or the client setup) lists every record under `not_sent` and
has no `batches`.

For a write failure, of one batch or many, `batches` lists each failed batch
with its 1-based batch number, inclusive record range, exit code, outcome and
message. For a single batch, the entry has the same exit code and message as
the error. For more batches, the message is the batch error line printed to
stderr.

Each batch's `outcome` says what happened to it:

- `not_sent`: the batch never left the CLI, for example the token was refused.
- `rejected`: the batch was not written.
- `unknown`: the batch may or may not have been written.

`records.maybe_duplicated` lists the range of each batch that may have been
written more than once, including failed batches; these ranges are not merged.
As on success, it is omitted when empty.

For example, this exit 16 error has the same failure as the Delivery section:

```json
{
  "error": {
    "exit_code": 16,
    "message": "2 of 3 batches written; failed: batch 2 (17)",
    "records": {
      "written": [[1, 2], [5, 5]],
      "failed": [[3, 4]],
      "maybe_duplicated": [[3, 4]]
    },
    "batches": [
      {
        "batch": 2,
        "records": [3, 4],
        "exit_code": 17,
        "outcome": "unknown",
        "message": "batch 2 of 3 (records 3-4) failed (exit 17): the Zerobus service stayed unavailable; outcome unknown, so those records may or may not have been written. Wait a few minutes. Check the table for records 3-4, then send only those again if missing."
      }
    ]
  }
}
```

Example for exit 10, without the `records` field. The profile has no
`zerobus_endpoint`:

```json
{
  "error": {
    "exit_code": 10,
    "message": "the profile MISSING_ENDPOINT has no zerobus_endpoint. Add `zerobus_endpoint = https://\u003cworkspace-id\u003e.zerobus.\u003cregion\u003e.\u003ccloud domain\u003e` to it. Find the workspace ID and region at https://github.com/databricks/zerobus-sdk/blob/purego/v0.2.0/README.md#1-connection-urls-and-workspace-id"
  }
}
```

## Exit codes

| Code | Meaning |
| --- | --- |
| 0 | all records written |
| 1 | unexpected error, a flag or argument error, or a failure that has no code below |
| 10 | configuration error: the profile has no zerobus_endpoint, or it is not valid (not https, or not a host that starts with a numeric workspace ID); the config file or the profile can't be loaded, or the profile is for the account console, has no valid host, or (with DATABRICKS_HOST unset) no host; the workspace host is not found or its TLS certificate is not valid; --target or --environment is set; the command runs in a bundle directory without --profile; or the token storage setting (DATABRICKS_AUTH_STORAGE, or auth_storage in [__settings__]) is invalid |
| 11 | the profile is not an OAuth M2M (service principal) profile, sets another auth_type, or a credential comes from an environment variable |
| 12 | the service principal's client ID or secret was rejected; the command stops and does not send later batches |
| 13 | the token request was denied (no grant on the table, or no such table), or Zerobus denied the service principal access to the table; the command stops and does not send later batches |
| 14 | Zerobus reports that the table does not exist (rare: after a token was issued); the command stops and does not send later batches |
| 15 | invalid input found before sending (parse error, unknown extension or --format, `--path -`, a repeated --path, --records or --format, size or UTF-8 pre-check) stops the command with no records written; a batch rejected by the server was not written, and the command tries later batches |
| 16 | at least one batch was written and at least one failed or was not sent, or no batch was written and failed batches had different exit codes |
| 17 | the service or token endpoint stayed unavailable, throttled or unreachable after retries; after two batches in a row fail with 17, the command stops and does not send later batches. The error reports the failed batch's outcome |
| 130 | stopped by Ctrl-C (SIGINT); earlier batches stay written, the batch in flight may or may not have been written, and later batches were not sent. After the report, the command ends by the signal. On Windows, every stop signal gives 130 |
| 143 | stopped by SIGTERM, as for 130 |
| 129 | stopped by the terminal closing (SIGHUP), as for 130 |

Codes 12, 13, 14, 15 and 17 are final exit codes only if no batch was confirmed
written and all failed batches share the same code. Exit code 12 means no batch
was confirmed written. A stop signal keeps its exit code (130, 143 or 129), even
after a written batch. Each batch error says what to do before you send its
records again. Run the command with `--debug` to see the underlying error.

## Other formats

Only JSON is supported today. Other input formats, such as a whole-file
format, may come later.
