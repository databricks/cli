---
description: How to write and change terminal (PTY) tests with ptytest
paths:
  - "acceptance/**/script"
  - "acceptance/**/test.toml"
  - "acceptance/internal/ptytest/**"
  - "libs/termemu/**"
  - "libs/cmdio/cmdiotest/termtest/**"
---

# Terminal (PTY) tests

Design, principles and the flag reference: [acceptance/internal/ptytest/README.md](../../acceptance/internal/ptytest/README.md). Grammar: [libs/termemu/tape/doc.go](../../libs/termemu/tape/doc.go). This file has the rules for working with them.

## When a change needs one

**RULE: Any change behind `cmdio.IsPromptSupported`, `cmdio.IsPagerSupported`, `cmdio.SupportsColor`, or a bubbletea/huh program needs a terminal test.** That covers pickers, prompts, spinners, pagers, Ctrl-C handling, and resize. An acceptance test with piped stdout takes the non-interactive path and never runs this code.

Use a plain `$CLI ...` line when stdout is enough.

## Writing one

**RULE: Place the test beside the feature it covers**, in the acceptance directory that owns the command. Use a quoted heredoc so the tape reaches `ptytest` unexpanded:

```bash
trace ptytest --size 160x40 -- $CLI aitools install <<'TAPE'
wait "Where should"
snapshot scope
key Enter
expect-exit 0
TAPE
```

**RULE: Set `GOOS.windows = false` in `test.toml` with a comment naming the reason.** ConPTY is not implemented yet.

Tests under `acceptance/cmd/aitools/` put the agent CLI stand-ins on PATH with `with_agent_clis` from `script.prepare`. Call that helper; do not prepend PATH yourself.

Evidence rules:

- **Wait only for text you have seen in the golden.** A wait that matches the wrong text moves the tape past the state the test is about.
- **Take `snapshot` before `expect-exit` when the final screen is the claim.** Nothing is captured at the end of the tape.
- **Start the terminal at the size the test needs, with `--size COLSxROWS` on the ptytest call.** Do not `resize` after the first draw: a first draw at the default width can wrap a path before the resize, and the wrapped draw can stay on screen beside the redrawn row. A wrapped path also escapes the `[TEST_TMP_DIR]` replacement. A label that the program builds from a full path and wraps itself, such as the scope select, needs this too; say why in a comment.
- **Put `settle` between `wait` and `type` at a prompt that discards typed-ahead input.** The auto-install question ignores input for 300 ms (`typedAheadWindow` in `cmd/aitools`).
- **A spinner that is still drawing does not settle.** Wait for the spinner's text, then take `snapshot --now` with the glyphs mapped in `test.toml`:

    ```toml
    [[Repls]]
    Old = '[⣾⣽⣻⢿⡿⣟⣯⣷]'
    New = '[SPINNER]'
    ```

  Prefer `wait-not` on the spinner's text to assert the finished state. A counter changes too often for a settle, so take `snapshot --now` with a replacement for it.
- **Never add `sleep` without a comment naming the window it covers.** Use `wait` or `settle`.
- **Use `key Ctrl-C` to test what a user does and `signal INT` to test what the process receives.**

## Running and updating

```bash
go test ./acceptance -run 'TestAccept/<dir>' -tail -test.v -update
```

For new `out.*` files, run `-update` twice. The first run reports the new file as unexpected. Then run without `-update` three times to confirm the test is stable. Read the `--- ptytest FAILED:` block in the output; it names the line and the screen at failure.

## Do not

- Assert on raw bytes. `wait` and `wait-not` compare the visible screen. Use `--raw` or `--stdout` only when the test checks the bytes on purpose.
- Regenerate goldens to make a flake pass. A flake is a bug in a wait, a settle, or the code under test.
- Add `sleep` to make a test pass.
- Put a machine path in a golden. Use a `[TEST_TMP_DIR]` replacement.
- Change `libs/termemu` internals without a chunk-invariance test in `libs/termemu/chunk_test.go`.
- Import `github.com/charmbracelet/x/vt` outside `libs/termemu`.

## Changing the harness

When you change `acceptance/internal/ptytest` or `libs/termemu`, run:

```bash
go test -race -count=5 ./libs/termemu/...
go test ./acceptance -run 'TestAccept/selftest/ptytest' -tail -test.v
```

`acceptance/selftest/ptytest` runs every tape command and every ptytest flag. If you add or change a flag, a command, or a principle, update the ptytest README in the same change. Grammar changes go in `libs/termemu/tape/doc.go`.

Not yet implemented: ConPTY. Do not write tests that depend on it.
