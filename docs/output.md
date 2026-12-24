# Principles for CLI output

There are four types of output:
1. Command output
2. Command error
3. Progress reporting
4. Logging

We try to adhere to the following rules:
* On success, the command's primary output is written to standard output.
  This is required to make commands composable in scripts.
* On error, the command's error message is written to standard error
  and the command exits with a non-zero exit code that says what kind of
  failure it was (see [Exit codes](#exit-codes)).
* Progress reporting may be provided to standard error,
  iff standard error is a TTY _and_ logging is disabled _or_ the logging
  output is different from standard error.
* Logging must be enabled explicitly.
  If enabled, it writes to standard error by default.
  Logging is **only** an aid to investigate issues and must not be relied
  on for command output, command errors, or progress reporting.

## Exit codes

| Code | Meaning |
| ---- | ------- |
| 0 | Success. |
| 1 | Any failure not listed below, including CLI defects. |
| 2 | Usage: the CLI rejected the command line or the bundle configuration, such as an unknown command or flag, a missing argument, or a bundle configuration that does not validate. |
| 3 | File system: a file or directory is missing or not accessible, or a program the command runs is not installed. |
| 4 | Authentication or permission: no credentials are configured, a login is missing or expired, or a service answered 401 or 403. A 403 can also mean a missing permission, which logging in again does not fix. |
| 5 | Rejected: a service refused the request for a reason a retry won't fix, such as 400, 404 or 409. |
| 6 | Transient: a retry may succeed, after a 408, 429 or 5xx answer, a network error or a timeout. |

A request that failed with 6 may still have taken effect, so retry a command
that creates or changes something only if repeating it is safe.

A command that reports several errors, such as a deploy that fails for more
than one resource or `air cancel` that fails for more than one run, exits with
the lowest of their codes, so 6 means that every
failure may pass on retry. A resource skipped because a resource it depends on
failed does not count.

A rate limit that the CLI recognizes exits 6 even when the service answered
with another status, such as a 403. Codes follow the status a service answers with, so a
4xx that a service uses for a state that passes, such as a resource that is
not ready yet, exits 5 although a retry can succeed.

Some configuration errors found while initializing a bundle, such as an unset
variable or a reference cycle, exit 1, since initialization also calls
services and reads files. A few failures get a less fitting non-zero code: a rate limit reported only
in the message of a 403 exits 4, a token endpoint that answers `invalid_grant`
with a 5xx exits 4, and a `databricks.yml` symlink into a directory the user
can't traverse exits 2 when the bundle root is discovered and 3 when it is set
with `DATABRICKS_BUNDLE_ROOT`. Commands generated from the API reject a missing
or malformed argument with exit 1, such as `jobs create` without `--json` or
`jobs get abc`. `bundle init` exits 1 for a template name or path it does not
know and for a `--config-file` that is not valid JSON, and shell completion
exits 0 even for a command line with an unknown flag, so that the shell still
gets the completions it can offer. `pipelines generate` exits 1 for a `spark-pipeline.yml` that
does not parse, and `pipelines query` and `pipelines show` exit 1 when the workspace has no SQL
warehouse to run on. A file that is missing in the workspace exits 3 through the file
commands, such as `fs cat`, as a local one does, and 5 through other API
commands, such as `workspace get-status`.

A failure that the CLI can't classify exits 1, so a script should treat any
non-zero code as a failure. A command that hands the process over to another
program, such as `bundle run` with a script, exits with that program's exit
code, which can be any value. A command that documents exit codes of its own
uses those instead. Code meanings are part of the CLI's interface and don't
change once released.
