---
description: How Go code reports errors, warnings, progress and logs to the user
paths:
  - "**/*.go"
---

# Logging and messages for the user

The mechanism a message goes through sets its severity, stream and format, and whether it is counted. Pick it by what the message reports:

| Message | Mechanism | Output |
| --- | --- | --- |
| Command output that scripts read | `cmdio.Render(ctx, ...)`, or `cmd.OutOrStdout()` | stdout |
| An error that ends the command | Return it. In a bundle command, one with a location or a separate detail is a diagnostic: `logdiag.LogDiag`, then return `root.ErrAlreadyPrinted` | `Error: ...` on stderr |
| A warning about the user's bundle or its deployment | A diagnostic: return it from a mutator's `Apply`, or `logdiag.LogDiag(ctx, diag.Warningf(...)[0])` | `Warning: ...` with its locations and detail; one raised while validating the config fails `bundle validate --strict` |
| A suggestion about the user's bundle | A diagnostic: return `diag.Recommendationf(...)` from a mutator's `Apply`, or `logdiag.LogDiag(ctx, diag.Recommendationf(...)[0])` | `Recommendation: ...` on stderr |
| Any other warning, such as a retry or a step of the CLI's own that failed | `log.Warnf(ctx, ...)` | `Warn: ...` on stderr, or in the `--log-file` |
| Progress (`Uploading ...`) | `cmdio.LogProgress(ctx, ...)` | A plain line on stderr, left out under `cmdio.WithQuiet` |
| A status line for people (`Deployment complete!`) | `cmdio.LogString(ctx, ...)` | A plain line on stderr, also under `cmdio.WithQuiet` |
| Detail for troubleshooting | `log.Debugf(ctx, ...)` | Only when the effective log level is `debug` or `trace`, whether `--log-level`, `--debug` or `DATABRICKS_LOG_LEVEL` sets it |

Warn only for things the user should know about and might act on; a warning a user can't act on goes to debug.

**RULE: Never write a severity into a message's text** (`Warning:`, `Error:`, `Note:`, `Notice:`) for `cmdio`, `fmt.Fprint*` or `libs/log`. Use the mechanism of that severity instead. `diag` has no info severity: an informational line is plain `cmdio.LogString` output.

**RULE: Report a warning about the user's bundle or its deployment as a diagnostic.** In a command that loads the bundle, `utils.ProcessBundle` or the command's own `logdiag.InitContext` puts the diagnostics state on the context that mutators, phases and the direct engine's resource methods (`DoCreate`, `DoUpdate`, ...) receive, so `logdiag.LogDiag` needs no extra plumbing there. It panics on a context without that state: commands that load no bundle, such as `bundle init`, use `log.Warnf`, and a test that reaches such code starts from `logdiag.InitContext(t.Context())`.
