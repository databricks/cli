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
profile selection pick it. User logins (`databricks auth login`) are not
supported yet. Credentials in the environment (`DATABRICKS_CLIENT_ID`,
`DATABRICKS_CLIENT_SECRET`) are refused: the command reads the service
principal from the profile.

The command mints a table-scoped OAuth token with the client-credentials
grant. The token is cached with the CLI's login tokens and reused by later
commands for the same workspace, service principal and table until it is about
to expire.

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

Or omit both flags and pipe to the command:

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
  16) echo "partially written: resend the records after the written range" ;;
  17) echo "service unavailable: retry later" ;;
  12|13) echo "fix the credentials or the grants of the service principal" ;;
  *)  echo "failed with exit code $code" ;;
esac
```

## Delivery

The records are sent with the Zerobus SDK unary client. They are packed into
batches of up to about 10 MB and sent one after another. Each batch lands
completely or not at all, so input up to 10 MB is all-or-nothing.

The SDK retries retryable failures, such as a timeout. A batch that is
retried after a timeout can be written twice, so delivery is at-least-once.

If a batch fails, the command stops. It reports which records were written,
which batch failed, and which records were not sent.

On exit 16, earlier batches were written. The message names the written
range, for example:

```
records 1-200 written; records 201-400 (batch 2 of 3) failed, so they may or
may not have been written; records 401-500 were not sent: ...
```

Resend only the records after the written range, here records 401-500. Do not
re-run the whole input: the written records would be written twice.

## Output

On success, the command prints one line:

```
Ingested 500 records (42310 bytes) into main.default.events in 1 unary batch(es) in 120 ms.
```

With `--output json`, it prints the same result as JSON:

```json
{"table":"main.default.events","records":500,"bytes":42310,"batches":1,"ingest_ms":120}
```

## JSON errors

With `--output json`, errors after flag parsing are printed to stdout as JSON.
Flag errors stay text. The shape is:

```json
{"error": {"exit_code": 16, "message": "...", "records": {"written": [1, 200], "failed": [201, 400], "failed_outcome": "unknown", "not_sent": [401, 500]}}}
```

`records` is there only when records were read. Each range is `[first, last]`,
1-based. A range is left out when it is empty. `failed_outcome` says what
happened to the failed batch:

- `not_sent`: the batch never left the CLI, for example the token was refused.
- `rejected`: the server refused the batch.
- `unknown`: there was no answer after retries.

Example for exit 16, a batch with an unknown outcome after earlier batches
were written:

```json
{"error":{"exit_code":16,"message":"...","records":{"written":[1,200],"failed":[201,400],"failed_outcome":"unknown","not_sent":[401,500]}}}
```

Example for exit 10, without the `records` field:

```json
{"error":{"exit_code":10,"message":"..."}}
```

## Exit codes

| Code | Meaning |
| --- | --- |
| 0 | all records written |
| 1 | unexpected error or flag error |
| 10 | configuration error: the profile has no zerobus_endpoint, or it is not valid (not https, no numeric workspace ID first, or for another workspace than the profile's workspace_id); the profile can't be loaded, has no host or is an account profile; --target or --environment is set, or the command runs in a bundle directory without --profile; or DATABRICKS_AUTH_STORAGE is invalid |
| 11 | the profile is not an OAuth M2M profile (no client_id and client_secret), or the credentials come from environment variables |
| 12 | the service principal's client ID or secret was rejected |
| 13 | the service principal may not write to the table, or the table does not exist |
| 14 | the table does not exist (after the token was issued) |
| 15 | input not valid (including an unknown file extension or --format), or the server rejected a record; nothing from the failed batch was written |
| 16 | partially written: earlier batches were written, the failed batch was not written or may or may not have been written, and the rest were not sent |
| 17 | the service or the token endpoint stayed unavailable, throttled or unreachable after retries |

## Other formats

Only JSON is supported today. Other input formats, such as a whole-file
format, may come later.
