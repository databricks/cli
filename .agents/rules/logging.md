---
description: How Go code reports errors, warnings, progress and logs to the user
paths:
  - "**/*.go"
---

# Logging and messages for the user

The mechanism a message goes through sets its severity, stream and format, and whether it is counted. Which stream each kind of output uses is in `docs/output.md`. Pick the mechanism by what the message reports:

| Message | Mechanism | Output |
| --- | --- | --- |
| An error that ends the command | Return it. In a bundle command, one with a location or a separate detail is a diagnostic: `logdiag.LogDiag`, then return `root.ErrAlreadyPrinted` | `Error: ...` on stderr |
| A warning in a bundle command | A diagnostic: return it from a mutator's `Apply`, or `logdiag.LogDiag(ctx, diag.Warningf(...)[0])` | `Warning: ...` with its locations and detail; `bundle validate --strict` fails on it |
| A warning in a command that sets up no diagnostics context | `log.Warnf(ctx, ...)` | `Warn: ...` on stderr, or in the `--log-file` |
| Progress (`Uploading ...`) | `cmdio.LogProgress(ctx, ...)` | A plain line on stderr, left out under `cmdio.WithQuiet` |
| A status or result line | `cmdio.LogString(ctx, ...)` | A plain line on stderr |
| Detail for troubleshooting | `log.Debugf(ctx, ...)` | Only with `--log-level=debug` or `--debug` |

Warn only for things the user should know about and might act on; diagnostics a user can't act on go to debug.

**RULE: Never write a severity into a message's text** (`Warning:`, `Error:`, `Note:`, `Notice:`) for `cmdio`, `fmt.Fprint*` or `libs/log`. Use the mechanism of that severity instead. `diag` has no info severity: an informational line is plain `cmdio.LogString` output.

**RULE: In a bundle command, report a warning as a diagnostic.** `utils.ProcessBundle`, or the command's own `logdiag.InitContext`, puts the diagnostics state on the context that mutators, phases and the direct engine's resource methods (`DoCreate`, `DoUpdate`, ...) receive, so `logdiag.LogDiag` needs no extra plumbing there. It panics on a context without that state.
