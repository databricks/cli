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

`workspace_id` in the profile is optional. When it is set, the command checks
that the Zerobus endpoint belongs to the same workspace.

The Zerobus endpoint is required. Its host starts with the numeric workspace
ID, then the region. To find the workspace ID and region of your workspace,
see https://github.com/databricks/zerobus-sdk/blob/2cc9be318979/README.md#1-connection-urls-and-workspace-id

The service principal needs USE CATALOG, USE SCHEMA, SELECT and MODIFY on the
table. Ask the table owner to grant them.

Select the profile with `--profile SERVICE_PRINCIPAL`, or let the usual
profile selection pick it. In a bundle directory, pass `--profile`. User logins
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

A file that holds one JSON array. The format is inferred from the `.json`
extension:

```sh
databricks zerobus ingest main.default.events --path events.json -p SERVICE_PRINCIPAL
```

Input as a JSON array:

```json
[{"id": 1, "name": "alice"}, {"id": 2, "name": "bob"}]
```

Input as JSON Lines, one object per line:

```
{"id": 1, "name": "alice"}
{"id": 2, "name": "bob"}
```

Read from stdin with `--path -`:

```sh
cat events.jsonl | databricks zerobus ingest main.default.events --path - -p SERVICE_PRINCIPAL
```

Or omit both flags and pipe to the command. Without `--records` or `--path`,
the command reads stdin until EOF:

```sh
cat events.jsonl | databricks zerobus ingest main.default.events -p SERVICE_PRINCIPAL
```

With `--path`, the format is inferred from the `.json`, `.jsonl` or `.ndjson`
extension. For another extension, set `--format json` (the only supported
value):

```sh
databricks zerobus ingest main.default.events --path events.data --format json -p SERVICE_PRINCIPAL
```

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
  16) echo "partially written: follow the next step in the message" ;;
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

If a batch succeeds after a retry, and an earlier attempt of it may have been
written, the batch may be in the table more than once. The command then warns
on stderr:

```
Warning: records 1001-2000 (batch 2) may be in the table more than once: the batch was retried after an attempt that may have written it. Check the table for duplicates.
```

If a batch fails, the command stops. It reports which records were written,
which batch failed, and which records were not sent. Records are numbered from
1 in input order; this is not the line number.

On exit 16, earlier batches were written. The message names the written
records, the failed batch, the records that were not sent, and the next step.
The next step depends on what happened to the failed batch.

If the service did not confirm the failed batch (for example no answer after
retries, throttling, an internal or unexpected error, or a canceled call), the
batch may or may not have been written. Check the table first:

```
records 1-2 written; records 3-4 (batch 2 of 3) failed, so they may or may not have been written; record 5 was not sent: the Zerobus service stayed unavailable. Wait a few minutes. Check the table for records 3-4, then send only records 3-5, or record 5 if records 3-4 were written
```

If the server refused the batch, or the CLI did not send it (for example a
token error before any attempt of the batch was sent), it was not written. The
message says what to fix before you send the rest:

```
records 1-2 written; records 3-4 (batch 2 of 3) failed and were not written; record 5 was not sent: Zerobus reports that the table main.default.events doesn't exist (server message: "no table"). Check the table name, then send only records 3-5 again
```

Do not re-run the whole input: records 1-2 would be written twice. Run the
command with `--debug` to see the underlying error.

Ctrl-C, SIGTERM (a canceled CI job, `timeout`) or the terminal closing stops
the write. The message names the records that were written, as for exit 16, and
says if the batch in flight may have been written. The command then ends by the
signal, so a shell loop stops too: the shell shows 130 for Ctrl-C and 143 for
SIGTERM (on Windows, 130). A second signal stops the command at once, without
the message.

## Output

On success, the command prints one line:

```
Ingested 500 records (42310 bytes) into main.default.events in 1 batch in 120 ms.
```

With `--output json`, it prints the same result as JSON. If a batch may be
written more than once, the result also has `maybe_duplicated`, a list of
`[first, last]` record ranges; it is left out when it is empty:

```json
{
  "table": "main.default.events",
  "records": 500,
  "bytes": 42310,
  "batches": 1,
  "ingest_ms": 120
}
```

## JSON errors

With `--output json`, errors that the command reports, including argument
errors such as a missing table name or both `--records` and `--path`, are
printed to stdout as a JSON object with the exit code. Unknown flags are
printed as text. Retry lines and warnings go to stderr.

`message` is for people and can change. Scripts use `exit_code` and `records`.

`records` is there when the write failed: the size and UTF-8 check before the
first batch, the client setup, or a batch. Each range is `[first, last]`.
Records are numbered from 1 in input order; this is not the line number. A
range is left out when it is empty. `failed_outcome` says what happened to the
failed batch:

- `not_sent`: the batch never left the CLI, for example the token was refused.
- `rejected`: the server refused the batch.
- `unknown`: the service did not confirm the batch (for example no answer
  after retries, throttling, an internal or unexpected error, or a canceled
  call), so it may have been written.

`records.maybe_duplicated` lists the batches written before the failure that
may be written more than once, as for a success.

Example for exit 16, a batch with an unknown outcome after an earlier batch was
written (the message is the first one in the Delivery section):

```json
{
  "error": {
    "exit_code": 16,
    "message": "records 1-2 written; records 3-4 (batch 2 of 3) failed, so they may or may not have been written; record 5 was not sent: the Zerobus service stayed unavailable. Wait a few minutes. Check the table for records 3-4, then send only records 3-5, or record 5 if records 3-4 were written",
    "records": {
      "written": [
        1,
        2
      ],
      "failed": [
        3,
        4
      ],
      "failed_outcome": "unknown",
      "not_sent": [
        5,
        5
      ]
    }
  }
}
```

Example for exit 10, without the `records` field. The profile has no
`zerobus_endpoint`:

```json
{
  "error": {
    "exit_code": 10,
    "message": "the profile MISSING_ENDPOINT has no zerobus_endpoint. Add `zerobus_endpoint = https://\u003cworkspace-id\u003e.zerobus.\u003cregion\u003e.\u003ccloud domain\u003e` to it. Find the workspace ID and region at https://github.com/databricks/zerobus-sdk/blob/2cc9be318979/README.md#1-connection-urls-and-workspace-id"
  }
}
```

## Exit codes

The command help is the source; this table copies it.

| Code | Meaning |
| --- | --- |
| 0 | all records written |
| 1 | unexpected error, a flag or argument error, or a failure that has no code below |
| 10 | configuration error: the profile has no zerobus_endpoint, or it is not valid (not https, not a host that starts with a numeric workspace ID, or for another workspace than the profile's workspace_id); the config file or the profile can't be loaded, or the profile is an account profile, has no valid host, or (with DATABRICKS_HOST unset) no host; the workspace host is not found or its TLS certificate is not valid; --target or --environment is set; the command runs in a bundle directory without --profile; or the token storage setting (DATABRICKS_AUTH_STORAGE, or auth_storage in [__settings__]) is invalid |
| 11 | the profile is not an OAuth M2M (service principal) profile, sets another auth_type, or a credential comes from an environment variable |
| 12 | the service principal's client ID or secret was rejected |
| 13 | the token request was denied (no grant on the table, or no such table), or Zerobus denied the service principal access to the table |
| 14 | Zerobus reports that the table does not exist (rare: after a token was issued) |
| 15 | input not valid (including an unknown file extension or --format), or the server rejected a record; no records were written |
| 16 | a failure after one or more batches were written; the failed batch was not written or may or may not have been written, and the rest were not sent |
| 17 | the Zerobus service or the workspace token endpoint is unavailable, throttled or unreachable (for the workspace host: a host that is found but doesn't answer; any Zerobus endpoint that can't be reached gives 17); if the service failed after the connection was made, the first batch may or may not have been written |
| 130 | stopped by Ctrl-C, SIGTERM or the terminal closing (SIGHUP); earlier batches stay written, the batch in flight was not written or may or may not have been written (the message says which), and the rest were not sent. After the report, the command ends by the signal, so a shell shows 128 plus the signal number (130 for Ctrl-C; always 130 on Windows) |

Codes 12, 13, 14, 15 and 17 come only before any batch is confirmed written; a
failure after one or more written batches is 16 (a stop signal stays 130 in
the error's exit code). Each write error message says which records were
written, which failed, and what to do before you send them again. Run the
command with --debug to see the underlying error.

## Other formats

Only JSON is supported today. Other input formats, such as a whole-file
format, may come later.
