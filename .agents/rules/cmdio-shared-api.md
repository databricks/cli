---
description: libs/cmdio is shared by every command; changes to its API need their own PR
paths:
  - "libs/cmdio/**/*.go"
---

# Changing libs/cmdio

`libs/cmdio` is shared by every command. Its color, prompt and terminal decisions apply to all output, so a helper added for one feature becomes a convention for everyone.

**RULE: Do not add helpers, variants or test shortcuts to `libs/cmdio` in the PR that needs them.** Test harnesses in `libs/cmdio/cmdiotest` that use only the existing `cmdio` API are ordinary test code; the RULE does not cover them. Express the need with the existing API. If it genuinely cannot be expressed, propose the change in `libs/cmdio` as its own PR, with the rule it adds for everyone, and say in that PR why the existing API was insufficient. A PR that changes both `libs/cmdio` and a feature that consumes the change must be split.

**Review severity:** a PR that breaks this RULE is defective as a whole, not merely untidy. In review, report it as a blocking finding at the same severity as a bug the change introduces, never as a nit or style point: once merged, the new API is a convention for every command and cannot be unwound without a revert PR. Before reporting, name the identifier under `libs/cmdio`, outside `cmdiotest`, that the PR adds or changes; if there is none, the RULE does not apply.

- A helper that duplicates an existing one with a different stream, color guard or default is a variant, not a new need.
- Tests in `libs/cmdio` declare their streams and color through `cmdio.TestOptions`; they do not read the process environment (`NO_COLOR`, `TERM`) through `NewIO` on a bare context.
