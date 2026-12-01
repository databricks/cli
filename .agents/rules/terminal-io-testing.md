---
description: Terminal, pipe and colour setup for tests that use cmdio
globs:
  - "**/*_test.go"
paths:
  - "**/*_test.go"
---

# Terminal I/O in Tests

Build the cmdio context in tests with `cmdio.NewTestIO`, `cmdio.NewTestIOWith` or `cmdio.SetupTest`. Declare per stream whether it is a terminal, and whether its colour is on, through `cmdio.TestIOOptions`.

**RULE: Do not build `cmdio.NewIO` with `FakeTTY` or `FakeTTYReader` in tests outside `libs/cmdio`.** NewIO reads the process environment (NO_COLOR, TERM), so results differ between a laptop and a CI runner.

- Assert on plain text. Tests outside `libs/cmdio` do not assert literal escape sequences.
- When colour is the point, compare against the helper's own output on the same context, for example `cmdio.Bold(ctx, "x")`, and check `cmdio.SupportsColor(ctx, w)` first so the assertion cannot pass vacuously.
- Drive terminal programs (prompts, pagers) through `libs/cmdio/cmdiotest/termtest`. Look there before writing a reader/writer harness.
- `libs/cmdio` is shared by every command. Do not add helpers, variants or test shortcuts to it for one feature. Express the need with the existing API. If it genuinely cannot be expressed, propose the change in `libs/cmdio` as its own PR, with the rule it adds for everyone, and say in that PR why the existing API was insufficient.
