# ptytest

ptytest runs a program on a pseudo-terminal, drives it with a tape (keys, waits and snapshots), and records the rendered screen. The text report goes to stdout, which the acceptance runner keeps as `output.txt`. With `--svg` each snapshot is also written as an image, and the acceptance runner keeps those as goldens too (see [SVG images and the replay](#svg-images-and-the-replay)).

This README covers the design, how to write and change a test, and the flags. The tape grammar is in [libs/termemu/tape/doc.go](../../../libs/termemu/tape/doc.go), and the screen model and PTY session are in [libs/termemu/README.md](../../../libs/termemu/README.md).

## Principles

Each principle gives its rule, its bound, a check that would falsify it, and the code that enforces it.

1. **Output is parsed as it arrives, and the exit status does not wait for output.** Every byte goes through the emulator, except bytes `--stdout` sends to a file. The status is available once the child is reaped. Drain bounds: `libs/termemu/ptyterm/doc.go`. *Falsified by* a snapshot that shows bytes the program never wrote. Code: `libs/termemu/ptyterm/session.go`.

2. **Assertions match the rendered screen, never the raw stream.** `wait`, `wait-not` and `wait-regex` match the visible text, with trailing blanks trimmed from each row. Scrollback needs `--history`. *Falsified by* a wait that passes on escape sequences with no visible text. A `wait-not` also passes on a blank screen, so the text must be seen first. Code: `libs/termemu/driver/driver.go`.

3. **A wait matches only a boundary frame.** A boundary frame has not changed for `FrameGap` (20 ms). That gap bounds a frame drawn in several writes but does not prove it complete: a pause longer than the gap inside one frame can yield a partial frame. Wait on text that only the complete frame shows. *Falsified by* a wait that passes on text that a later write removes from a frame the program had finished drawing. A later snapshot can differ from the matched frame when the program keeps running, so the claim is about the matched frame only. Code: `libs/termemu/driver/frame.go` (`FrameGap`, `NoFrameTimeout`).

4. **Settle waits for quiet, and `--now` does not.** `settle` returns once boundary frames have matched for `--settle` (300 ms), and before `--max` (5 s by default). `snapshot` settles unless it has `--now`, which flushes held text and captures at once. A changing screen, such as a spinner, never settles: wait for its text, then `snapshot --now`. *Falsified by* a settle that returns while boundary frames still differ. Code: `libs/termemu/driver/frame.go` (`sameFrame`).

5. **Sleeps and settles do not show that a program is ready for input.** A sleep is a fixed delay and a settle is a window of quiet. The one accepted case is the consent prompt, which discards input for `typedAheadWindow` (300 ms) after its question is written. Settle for longer than that window before typing, such as `settle 1s`: the default 300 ms settle can return inside the window. A lone Esc waits `termemu.EscDisambiguationDelay` (250 ms) before the next write, so an Esc read with the next bytes is unlikely; see the constant in `libs/termemu/keys.go` for why. *Falsified by* a typed reply that the program discards after the settle returned. Where a program exposes readiness, wait for that. Code: `cmd/aitools/autoinstall_ask.go`.

6. **`key` and `signal` reach different targets.** A key writes a byte to the PTY, so Ctrl-C becomes SIGINT only in cooked mode. A signal is sent by the harness: KILL goes to the child's process group, and INT, TERM, HUP and WINCH go to its pid. `expect-signal` requires death by that signal, so a program that handles INT and exits with status 130 fails it. *Falsified by* an `expect-signal` that passes after a clean exit. Code: `libs/termemu/ptyterm/session_unix.go` (`Session.Signal`).

7. **The screen shows the program's bytes, and the harness replaces the text afterwards.** ptytest does not change what the program wrote, so `wait`, `wait-not`, `wait-regex` and `snapshot` see the raw values. The acceptance harness replaces the text of `output.txt` after the run, for every test, so one script's `Distinct` values are numbered in order across its whole output. *Falsified by* a wait that matches a placeholder the program never drew, or a golden that shows a raw value a replacement should have matched. A value that crosses a row break is not replaced (Known quirks). Code: `acceptance/acceptance_test.go` (the pass that `doComparison` runs on `output.txt`).

8. **The emulator answers the queries a program waits on.** It answers DSR 6 and OSC 10 and 11 itself, so termenv and huh do not wait for a reply that never comes. Replies are best effort: the queue holds 64 KiB, drops its oldest whole replies beyond that, and does not report a dropped reply. *Falsified by* a program that stalls on a query the emulator should answer. Code: `libs/termemu/screen.go` (`WithReplies`).

9. **The child runs in one canonical environment, and `--env` changes it.** `ptyterm.ScrubEnv` removes the 24 agent-detection variables in `agentEnvVars`, plus `COLUMNS` and `LINES`. The binary's `canonicalEnv` removes `TERM` and the color and CI variables in `pinnedEnvVars`, and its own `ACC_REPLAY_DIR` and `PTYTEST_SIZE`; `--term` then sets `TERM`. `--env K=V` applies last. The maps are the authority, and the CI names must match the `unset CI` line in `acceptance/cmd/aitools/auto-install/script.prepare`, which the non-terminal runs use; `TestPinnedCIVarsMatchHarnessScript` checks that. Probes of installed agents still read `PATH`, so a pin does not make detection machine-independent. The acceptance harness sets `LC_ALL=C`. Signal dispositions are reset at start (`libs/termemu/ptyterm/doc.go`, Signal dispositions). *Falsified by* a shell-exported `NO_COLOR` or `CI` that reaches the child. Code: `libs/termemu/ptyterm/env.go`, `acceptance/internal/ptytest/main.go`.

10. **A failure leaves evidence in the test log.** A failed run prints the failing line, the screen and the raw tail to stderr, and the harness keeps stderr in `output.txt`. The tape is parsed before the program starts, so a tape that does not parse starts nothing. *Falsified by* a failed run that prints no failure block on stderr. Code: `acceptance/internal/ptytest/main.go`.

11. **Layering is checked by review, not by a test.** `libs/termemu` is the screen model and never starts a process; only it imports the emulator library. `ptyterm` runs processes and knows no tapes. `driver` drives a `Terminal` and knows no tapes, Sinks or testing. `tape` parses tapes and runs each command on a `driver`. Only `termtest` and the test fixture `internal/termfake` import `testing` among the non-test packages of `libs/termemu`. *Falsified by* a non-test import that breaks these rules, which `go list -f '{{.ImportPath}}: {{.Imports}}' ./libs/termemu/...` shows. Code: `libs/termemu/tape/doc.go`, `libs/termemu/driver/doc.go`.

12. **Windows is gated per test, and `-inprocess` skips terminal tests with a reason.** `Start` returns `ErrUnsupported` on Windows, so tests set `GOOS.windows = false`, which `getSkipReason` honors. Under `-inprocess`, a script that runs `$CLI` through ptytest is skipped (`inprocessSkipReason`), because the in-process CLI has no terminal and `$CLI` is `acceptance/bin/callserver.py`, a stand-in rather than the binary. The check reads the `script` file only, so a ptytest call in `script.prepare` is not seen. `-forcerun` runs a skipped script anyway. *Falsified by* an `-inprocess` run that runs a `$CLI` ptytest script without `-forcerun`, or that skips one without giving the reason. Code: `acceptance/acceptance_test.go` (`getSkipReason`, `inprocessSkipReason`), `libs/termemu/ptyterm/open_windows.go`.

## Writing a test

Any change behind `cmdio.IsPromptSupported`, `cmdio.IsPagerSupported`, `cmdio.SupportsColor`, or a bubbletea or huh program needs a terminal test. That covers pickers, prompts, spinners, pagers, Ctrl-C handling and resize. An acceptance test with piped stdout takes the non-interactive path and never runs that code.

Place the test beside the feature it covers, in the acceptance directory that owns the command, and set `Fixtures.ptytest = true` in its `test.toml` (or a parent's), which builds ptytest and puts it on `PATH`. A test is a quoted heredoc, so the tape reaches ptytest unexpanded:

```bash
# The scope labels hold full paths, so the terminal is wider than the default to
# keep them on one row. Most tapes use the default size (see Size below).
trace ptytest --size 160x40 -- $CLI aitools install <<'TAPE'
wait "Where should"
snapshot scope
key Enter
expect-exit 0
TAPE
```

- **Raw text.** A wait matches what the program drew, before the harness replaces it in the golden. Wait for the raw value, such as `wait "/tmp/..."`, and let the golden show the placeholder.
- **Evidence.** Wait only for text you have seen on the screen: a wait that matches the wrong text moves the tape past the state the test is about. The golden shows a value's placeholder, so look at the raw screen for the text to wait on. Take `snapshot` before `expect-exit` when the final screen is the claim, because nothing is captured at the end of the tape. Use `key Ctrl-C` to test what a user does and `signal INT` to test what the process receives.
- **Size.** Use the default size (120x40) unless the test needs another. When the tapes in a directory need another size, set `Env.PTYTEST_SIZE` in its `test.toml`; a directory's `test.toml` sets it for the directories below it too. Pass `--size COLSxROWS` on a ptytest call only when that tape needs a size the rest of its directory does not, and say why in a comment above it. Do not `resize` after the first draw: a first draw at the default width can wrap a path before the resize, and the wrapped draw can stay on screen beside the redrawn row. A wrapped path also escapes the `[TEST_TMP_DIR]` replacement. A label that the program builds from a full path and wraps itself, such as the scope select, needs this too; say why in a comment.
- **Typed-ahead input.** At a prompt that discards typed-ahead input, put a `settle` longer than the program's discard window between `wait` and `type`. The consent prompt discards for 300 ms (`typedAheadWindow` in `cmd/aitools`), so use `settle 1s`. A plain `settle` has a 300 ms window and can return inside the discard window. Settle waits for quiet, not readiness (principles 4 and 5).
- **Spinners.** A spinner that is still drawing does not settle (principle 4). Wait for the spinner's text, then take `snapshot --now` with the glyphs mapped in `test.toml`:

  ```toml
  [[Repls]]
  Old = '[⣾⣽⣻⢿⡿⣟⣯⣷]'
  New = '[SPINNER]'
  ```

  Prefer `wait-not` on the spinner's text to assert the finished state. A counter changes too often for a settle, so take `snapshot --now` with a replacement for it.
- **Sleeps.** Never add `sleep` without a comment naming the window it covers. Use `wait` or `settle`.
- **Windows.** Set `GOOS.windows = false` in `test.toml` with a comment naming the reason (principle 12). ConPTY is not implemented yet (Not yet).
- **Agent CLI stand-ins.** Tests under `acceptance/cmd/aitools/` get the stand-ins on PATH from `with_agent_clis` in `script.prepare`. Call that helper; do not prepend PATH yourself.

## Changing a test

Run one test, and update its goldens with `-update`:

```bash
go test ./acceptance -run 'TestAccept/<dir>' -tail -test.v -update
```

For new `out.*` files, run `-update` twice. The first run reports the new file as unexpected. Then run without `-update` three times to confirm the test is stable. Read the `--- ptytest FAILED:` block in the output: it names the line and the screen at failure.

When you change `acceptance/internal/ptytest` or `libs/termemu`, run the commands under "Testing a change" in [libs/termemu/README.md](../../../libs/termemu/README.md). A new or changed flag, command or principle updates this README in the same change. Grammar changes go in `libs/termemu/tape/doc.go`.

Review checklist:

- A flake is a bug in a wait, a settle or the code under test. Do not regenerate a golden to make a flake pass, and do not add a `sleep`.
- Assertions use the visible screen. Use `--raw` or `--stdout` only when the test checks the bytes on purpose (principle 2).
- A golden has no machine path; use a `[TEST_TMP_DIR]` replacement.
- A change to `libs/termemu` internals comes with a chunk-invariance test in `libs/termemu/chunk_test.go`.
- Only `libs/termemu` imports the emulator library (libs/termemu/README.md, Layering).

## Flags

Defaults come from `main.go`. The last column names the tests that run each flag through the binary.

| Flag | Default | Meaning | Run by |
|---|---|---|---|
| `--size COLSxROWS` | `PTYTEST_SIZE`, else `120x40`, ptyterm's default | PTY size, set at start. `PTYTEST_SIZE=COLSxROWS` in the environment gives the size when the flag is not set, so a test directory can set one size with `Env.PTYTEST_SIZE` in its `test.toml`; the flag wins over it, and the program does not see the variable | selftest (`60x20`), `cmd/selftest/tui` (`Env.PTYTEST_SIZE`), `main_unix_test.go` |
| `--term TERM` | `xterm-256color` | `TERM` for the program; `--env TERM=` wins | selftest (`vt100`), `main_unix_test.go` |
| `--background dark\|light` | `dark` | Background the screen reports to OSC 10 and 11 queries, the colors the SVG images draw: `dark` is light gray on near-black (`#d4d4d4` on `#1e1e1e`), `light` is black on white | selftest (both modes) |
| `--timeout D` | `60s` | Bound on the run's tape, counted from just before the program starts. Output after the exit is still drained after this bound, within the drain limits in `libs/termemu/ptyterm/session_unix.go` | selftest (`1s`), `main_unix_test.go` |
| `--wait-timeout D` | `10s` | Bound on each wait and on the exit wait | selftest (`500ms`), `main_unix_test.go` |
| `--settle D` | `300ms` | Quiet window that `snapshot` waits for; must be positive | selftest (`2s`, against the default `300ms`) |
| `--stdout FILE` | off | Program's stdout goes to FILE, not the terminal | selftest |
| `--raw FILE` | off | Every byte the PTY delivered, escapes included | selftest, `main_unix_test.go` |
| `--tape FILE` | stdin | Read the tape from FILE | selftest |
| `--env K=V` | none | Added last to the child environment; repeatable | selftest |
| `--svg` | off | Write each snapshot as `out.NAME.svg` in the current directory, one screen per file, the size of the terminal | selftest (its `out.*.svg` files) |

`FrameGap`, `NoFrameTimeout` and the drain constants are not flags. Change a flag only in a test that needs it, with a comment.

## SVG images and the replay

`--svg` writes each snapshot as `out.NAME.svg` in the current directory, and the acceptance runs there, so the file is the test's own output and the harness compares it with its golden. A snapshot without a name is numbered as in the text report. Each file shows one screen: no tape steps, no title, and only the visible rows for `snapshot --all`, whose scrollback stays in the text report. The colors follow `--background`. The cursor is not drawn, so the goldens do not show it. A name is unique within a test directory: a second ptytest run that writes an `out.NAME.svg` already written fails, since its image would replace the one the golden compares.

The images are for reviewing what the text cannot show: colors, bold and other styles, background bars and wide glyphs. The text report stays the assertion of what the screen says.

**Replacements.** The harness replaces the SVG file the way it replaces `output.txt`, so a value that the screen shows as a placeholder in the text also shows as one in the image. The file has one line per screen row. Text in the default style is written bare, and each other run of one style is one `<span>`, so a value the program drew in one style is one piece of the file, and the harness replaces it. The limits are the same as for `output.txt`, with one more:

- A value that crosses a row break is not replaced (Known quirks).
- A value that crosses a style change is not replaced either. A path that begins in a highlight and ends outside it is split. Keep a value inside one style, or check the golden for the raw value.
- A wide glyph is its own span two cells wide, so the text after it stays where it was, and a value that holds one is not replaced.
- A value that holds `&`, `<` or `>` is not replaced, since the file holds its escape (`&amp;`, `&lt;`, `&gt;`).
- Numbers in the markup carry a unit (`12px`), so a numeric replacement, which matches a whole number, cannot reach them. The bare numbers are the `viewBox`, the years in the namespace URLs (`2000` and `1999`), and an all-digit color such as `#808080`. A numeric replacement equal to one of them rewrites it, and a rewritten namespace makes the image render blank.
- Text is escaped with `&amp;`, `&lt;` and `&gt;`. A replacement whose value is a part of one of those names, such as `lt` or `t`, rewrites the escape in the file, although it would have rewritten the same letters in ordinary text too.

**Replay.** A replay is off by default, CI included, because the recording holds every frame in memory until the run ends. Turn it on with the harness's `-replay` flag, such as `go test ./acceptance -run 'TestAccept/<dir>' -replay`. The harness then sets `ACC_REPLAY_DIR` to `acceptance/build/ptytest/<test dir>` (with `~N` appended for variant N), and each ptytest run writes its run there as an animated SVG, from just after the program starts. The variable is not passed on to the program. The run is recorded beside the tape (`driver.Record`), so output between steps, such as a `sleep` or an exit wait, is in the replay. The replay is drawn as a terminal window titled with the test's directory and the terminal's size. The recording keeps each screen the wait rules would accept as a frame, with its snapshot name and real time in the window's status bar, where the exit status appears once the program has exited; a screen that changes without a 20 ms pause has no frame until it pauses, and output after the exit is kept up to the drain's end. The replay is paced for a person to watch: the screen before each key, resize or signal stays at least 1 s, the actions of a burst are 0.4 s apart, and a pause over 3 s is shortened to 3 s; pauses are only inserted, so frames between actions, such as a spinner's, keep their real spacing. The keys are shown on an input line in the status bar, and the exit line gives the real and, when they differ, the paced length. The replay is as wide as its widest screen. The first run of a test is `replay.svg`, the next ones `2.replay.svg`, `3.replay.svg`, and so on. The harness clears the replay files (`*replay.svg`) directly in the directory before the test, so the files are that run's, and the directories of nested tests are left alone. The path is printed as a `TESTLOG:` line on stderr, which the harness logs under `go test -v` and keeps out of `output.txt`. A replay that cannot be written is a `TESTLOG:` note, and the run keeps its result.

The replay shows the program's run raw: no replacement is applied, so a machine-specific value appears as the program drew it, and the cursor is drawn at its cell. It is for local inspection only. It is not compared, it is not committed (`acceptance/build` is ignored), and nothing should copy it into a golden.

## Layout

```
acceptance/internal/ptytest    the ptytest binary: flags, tape input, canonical environment, text output, SVG images, replay
libs/termemu                   screen model: Screen, Snapshot, Cell, Style, Color, Key, text renderer
libs/termemu/driver            the Terminal interface, the Driver and its frame, settle and exit rules, the Recording
libs/termemu/svg               SVG images of a snapshot and an animated replay of a recording
libs/termemu/tape              tape parser, Runner, Sink interface, text sink
libs/termemu/ptyterm           PTY session: Start, Write, Resize, Signal, Wait, Drain, ScrubEnv
acceptance/selftest/ptytest    acceptance test: every tape command and every ptytest flag
```

## Known quirks

- A machine-specific value that crosses a row break is not replaced, because the harness matches the text of one row and the break splits the value. Give the terminal enough columns, with `Env.PTYTEST_SIZE` or `--size` (see Size above), so the value stays on one row, and say in a comment why the size is what it is.
- A machine-specific value that crosses a style change is not replaced in an SVG golden, since the image puts each style in its own span (SVG images and the replay).
- A variation selector that arrives after a flush of its base joins it only when the base's width is unchanged. Test the exact bytes.
- The profile name derived from a loopback host is `http://127`, which the harness does not replace, so a test that shows it adds a `[[Repls]]` entry.

## Not yet

- **Windows and ConPTY.** Terminal tests stay gated off on Windows until a ConPTY session implements the `ptyterm` interface.
