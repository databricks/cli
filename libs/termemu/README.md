# libs/termemu

libs/termemu models a terminal screen and drives a program so a test can read the screen the way a user sees it. Its consumer is the acceptance harness's `ptytest` binary, whose rules for writing terminal tests are in [acceptance/internal/ptytest/README.md](../../acceptance/internal/ptytest/README.md). Go tests drive a program in the test process through the same screen.

| Package | Role |
|---|---|
| `libs/termemu` | Screen over the x/vt emulator: `Snapshot` and its text rendering, key encodings, `ExitStatus`, `Tail`, and the raw log option. |
| `libs/termemu/ptyterm` | Runs a child on a PTY and feeds its output to a `Screen`: start, write, resize, signal, `Wait`, `Drain`, and the environment scrub. |
| `libs/termemu/pipeterm` | Runs a function as a goroutine of the test process, with an input pipe and a `Screen` that takes its writes directly. |
| `libs/termemu/driver` | The `Terminal` interface and the `Driver`: one method per step (type, key, wait, settle, snapshot, resize, signal, exit), with the rules that decide when each step has happened. The `Recorder`, which keeps a run's timeline as a `Recording`. |
| `libs/termemu/svg` | Draws a screen as an SVG image (`Snapshot`) and a `driver.Recording` as an animated replay (`Replay`), in the dark or light theme. |
| `libs/termemu/tape` | The tape DSL: the parser and the `Runner`, which runs each command as one `Driver` call and adds the snapshots, the exit lines and the failure report, written to a `Sink`. |
| `libs/termemu/termtest` | Go tests: a session over a `Driver` that fails the test with the screen and the raw tail, and `Golden`. |

## Layering

- Within `libs/termemu`, only the top-level package imports the emulator (`github.com/charmbracelet/x/vt`) and ultraviolet, and converts their types to `Cell`, `Style` and `Color`.
- `ptyterm` imports `termemu` and `x/sys/unix`. It feeds bytes to the `Screen` and interprets no escape sequences. It does not import `tape`, `driver` or `testing`.
- `pipeterm` imports `termemu` only. It does not import `testing`.
- `driver` imports `termemu` and the standard library. It knows no tapes, no Sinks and no testing: a failure is returned as an error, with the screen and the raw tail in a `View` for the caller to show.
- `svg` imports `termemu`, `driver` for the `Recording` type, and the standard library. It knows no tapes and no testing, and it renders from copies of the screen, so it never holds the screen's lock.
- `tape` imports `driver`, `termemu` and the standard library. It never starts a process: it reaches the program through `driver.Terminal`, which `ptyterm.Session` and `pipeterm.Session` implement.
- `termtest` imports `driver` and `termemu`, and `testing`. It is for Go tests and does not import `tape`.
- `internal/termfake` is a `driver.Terminal` for the tests of `driver` and `tape`.

## The screen contract

- `Write` feeds bytes to the emulator. A trailing printable grapheme is held until the next write or `Flush` commits it, since a later byte can extend it. An escape or CSI sequence without its final byte is held whole until the byte arrives (`maxHeldEscape`), so every sequence is classified the same however the reads split it. A control string's payload is never held or classified; it reaches the emulator as it arrives.
- `Flush` commits the held grapheme and notifies subscribers if the screen changed. `ptyterm` flushes once output has been idle for the hold gap (20 ms, `defaultHoldGap`). `Snapshot` never commits held text, so a caller that writes in-process calls `Flush` first. `FlushSnapshot` does both under one lock.
- `Snapshot` does not change the screen. `Generation` increases on every non-empty write and every resize, so a waiter can tell whether a snapshot is newer than the last one it read. `Progress` returns the generation and the pending flag without copying the grid.
- `Preview` returns the screen as a commit of its held run would show it, with whether the screen is at a boundary, read under one lock. It changes nothing: the run is drawn on a scratch emulator that `Preview` keeps for reuse, and nothing is committed, notified, written to the raw log or the replies, or moved to another generation. The held run is drawn with the default pen and the default character set, since x/vt exposes neither, so a held DEC line-drawing character shows as its ASCII letter until it commits; nothing the CLI draws uses line drawing. Scrolling inside a scroll region is not mirrored. These limits are documented on `Preview`.
- `Boundary` returns the generation at the last write that left the stream outside every escape sequence, control string and UTF-8 sequence. A `Screen` is at a boundary when its `Generation` equals `Boundary`. A held run can sit at a boundary, since it is complete text there.
- `Subscribe` callbacks run after the lock is released, one at a time. Notifications coalesce: at most one is pending.
- The screen answers DSR 6 and OSC 10 and 11 itself (`WithReplies`), so a program that waits for a reply does not stall. A ptyterm session writes the answers on its own descriptor, so a WriteContext deadline for typed input cannot drop one. Replies queue up to 64 KiB (`maxReplyQueue`). Beyond that the oldest whole replies are dropped without a report.
- The screen reports a dark terminal by default, white on black. `WithDefaultColors` changes what OSC 10 and 11 report.
- `WithLFMapping` maps a line feed outside a control string to CR LF before the emulator sees it. The mapping is the screen's, so `CSI 20 l` and `ESC c` do not turn it off, and the raw log keeps the bytes as written.
- Insert mode (`CSI 4 h`) shifts the cells at the cursor right, as xterm does. Before each grapheme the screen sends ICH (`CSI n @`) with the grapheme's cell width, so x/vt does the shift, and a grapheme that does not fit wraps first. A wrap is an index and an absolute column 0, not CR and LF, so origin mode does not apply its top margin twice. The screen sends ICH itself, so the wide glyphs ICH would lose are printed again after it. x/vt reports insert mode and autowrap through its mode callbacks, and `RIS` clears insert mode. REP (`CSI n b`) repeats the last ASCII character through the same path, so each repeat is inserted, not overwritten. Known gap: x/vt keeps a pending wrap through `CSI 1 K` and `CSI 2 K`, but the screen clears it, since it cannot read EL's parameter across writes; a grapheme after those at the margin overwrites the next row instead of shifting it. The sequences the screen keeps the wrap for are `keepsWrapPending`.

## Images (package `svg`)

`svg.Snapshot` draws one screen as one SVG document, and `svg.Replay` draws a `driver.Recording` as an animation of its frames. Both use only the screen's cells, styles, cursor and the theme, so they need no emulator and no process. `svg/palette.go` holds the two themes, dark and light, which `ptytest --background` selects. The theme is an argument of the renderer, not a field of the snapshot, so the same screen can be drawn on either page.

- A screen is a `foreignObject` holding one `div` per row. Runs are the unit: maximal stretches of one effective style, after the colors are resolved and an explicit default or an unrendered attribute is dropped. Text in the default style is bare and any other run is one `span`. Inside a run, a wide glyph gets its own span, two cells wide, and so does a box-drawing or block character (below).
- Box-drawing and block characters (U+2500-U+259F) are drawn as shapes that fill the cell, as terminals draw them, so lines join across rows whatever the row height. The character stays in the row's text, in a span of its own whose glyph is transparent, and the shape is at most two solid boxes, the span's `::before` and `::after`, placed in the span's own layout, a 1ch column. Solid boxes stay visible when a viewer scales the image down, which background images do not. A run of a character whose shape spans the cell is one span. A character whose shape needs more boxes is drawn from the font: the double tees and cross, and junctions whose arms on one axis differ in weight. So are dashed lines, diagonals, lines that mix single and double strokes, the shades, and a character followed by a combining mark. See `svg/boxdraw.go`.
- A snapshot image is the size of its screen, blank rows included, and a replay frame is the size of its screen, at one cell size. The coordinates are tenths of a pixel with a `viewBox`, so the 11.5 px font has no decimal point and every length carries a unit: a numeric replacement, which matches a whole number, cannot reach a length. The `viewBox`, the years in the namespace URLs and an all-digit color are the bare numbers that remain, so a numeric replacement can reach them (see the ptytest README).
- The text is escaped with `&amp;`, `&lt;` and `&gt;`. The root's font stack names monospace faces; a viewer without them falls back to its own monospace face, and the cells keep their width because a wide glyph is a fixed-width span.
- The cursor is not drawn in a snapshot. A styled cell would split the text it sits in, and the goldens must not depend on the cursor's place.
- `svg.Replay` draws every frame at the same top, as a group whose opacity a discrete SMIL animation switches during the frame's time. Each animation names only its frame's start and end, so the file grows linearly with the frames. A viewer without SMIL shows the first frame. The marks of the recording name the frame before them. The replay is drawn as a terminal window: the title bar holds the caller's title (`ReplayOptions.Title`) and the terminal's size, and the status bar under the screen holds each frame's real time and names, the exit from its time on, and an input line with the run's actions (input, resize, signal). The chrome is a fixed set of elements, about 1 KB, so it does not grow with the frames. The replay is drawn on a paced clock (`svg/pace.go`): pauses are inserted before and between the actions, and a long idle gap is shortened, so a run driven at test speed can be watched, while the captions keep the real times. The replay draws the cursor, and it places each cell on its column with an x list; a cell of several code points is drawn in an element of its own, since an x list gives one position per character.

`ptytest` writes each snapshot through `svg.Snapshot` and names it in the recording, so `tape` knows neither images nor recordings.

## Frames, settle and waits (package `driver`)

The rules are in [driver/doc.go](driver/doc.go). In short: a wait or settle judges only frames, and what a frame is depends on the terminal.

- On a gapped terminal (`ptyterm`), a frame is a screen that stays unchanged for `FrameGap` (20 ms). That gap bounds a frame drawn in several writes but does not prove it complete. A wait that sees no frame for `NoFrameTimeout` (2 s) fails with `no frame boundary`.
- On a `BoundaryReporter` terminal (`pipeterm`), a frame is the screen at the end of a program write that did not end inside an escape sequence, control string or UTF-8 sequence. It is read with `Screen.Preview`, so a wait with `History` finds the scrollback. No gap is waited for, and `FrameGap` does not apply. A frame is never cut inside a write, but a program that draws one screen in several writes shows a frame after each.
- `Wait` returns the first frame that matches. `Settle` returns once frames have matched for `SettleWindow` (300 ms), and gives up after `SettleMax` (5 s, or twice the window if longer). Quiet is not readiness: a program can be quiet while still starting.
- `WaitExit` returns the status without waiting for output. The caller drains the output with `Drain` after it has reported the status, and a drain that gives up is a truncation that the caller shows as a note.
- A Go caller that sees a failure gets a typed error: `WaitTimeoutError`, `ProgramExitedError`, `ExitTimeoutError`, `ExitMismatchError`, or the sentinels `ErrNoFrame`, `ErrStillChanging` and `ErrHarnessKilled`.

## Recording (package `driver`)

`driver.Record(ctx, term)` starts a `Recorder`, which subscribes to the screen once and runs until `Stop`, or until `ctx` ends its sampling of frames. The `Driver` writes its input, resizes, signals, exit and captures to it through `Options.Recorder`, and `Mark` names the frame the run showed last. `Stop` returns the `Recording`, which holds the frames and the events in the order they happened, with their times from `Record`.

- Frames are sampled at the points a wait would accept at the default `FrameGap` (20 ms), whatever the driver's `FrameGap` is: a screen that stays unchanged for 20 ms and is not pending, or a pipeterm boundary. A frame that repeats the last one, or is older than it, is dropped. A screen that changes without a 20 ms gap has no frame until it pauses, as a wait would not match it. A mark is recorded with the screen its snapshot showed, so it names that screen even when a newer frame was recorded first. The events (input, resize, signal, exit, mark) are kept in full.
- Output is recorded through the drain, since frames can follow the exit. `Stop` records the final screen, so the call goes after the run's `Drain`. Output that arrives after `Stop` is not recorded.
- The recorder copies the screen under its lock (`Preview`) and never renders there, so a slow consumer of the recording does not hold up the program.
- A pipeterm program is recorded from its first write when `Record` is called before `Run`. A ptyterm child starts reading its output inside `ptyterm.Start`, so `Record` can subscribe after that output has reached the screen. The recording starts with the screen as it stood at `Record`, so frames the program drew before then are not in it, and its timeline starts at `Record`.
- A status the harness caused (a kill of a run that ended) is not an exit of the program, so it is not recorded.

## Process contract (package `ptyterm`)

- The child becomes a session leader with the PTY as its controlling terminal (`Setsid`, `Setctty`), so Ctrl-C written to the PTY raises SIGINT in cooked mode.
- The child starts with default dispositions for INT, QUIT, HUP, TERM and PIPE, whatever the parent inherited (`withDefaultSignals`). Only a signal the parent ignores is touched during start, so a parent's handler sees each signal once.
- The PTY slave stays open in the parent until the child is reaped, so a child that reopens its terminal after closing its stdio keeps its output.
- `Session.Signal` sends to the child's pid, except KILL, which goes to the process group.
- `ScrubEnv` removes the 24 agent-detection variables (`agentEnvVars`) and `COLUMNS` and `LINES`. The `ptytest` binary also pins the color and CI variables.
- `Close` sends TERM to the child's process group while the child runs, and KILL to it if the child is still running after `termGrace` (1 s). A status reaped after a harness kill is marked `Killed`. Once the child is reaped, nothing is sent by group ID, since the ID may then name another group (the one exception is the gap between the kernel collecting the child and `Wait` returning, see `signalGroup`): a process that outlives the child is not signaled, and the drain bounds decide when its output stops. `Signal(os.Kill)` follows the same rule.
- After exit, `Drain` reads the PTY until it ends, until `drainIdle` (2 s) of silence, or until `drainLimit` (10 s) after the exit. A cut-off drain reports `ErrOutputTruncated`, which the tape prints as a note.
- The truncation case needs a terminal that outlives its session leader. Linux keeps it open while a descendant holds the slave. darwin revokes the terminal when the leader exits (`VNOP_REVOKE` in xnu's `kern_exit.c`), so the PTY ends at the exit and `Drain` reports nil. The tests that expect truncation are Linux-only; darwin has a variant of the output-after-exit test that checks what still holds there.
- `Wait` returns the status without waiting for output. `Drain` waits for output. Once `Drain` returns nil or `ErrOutputTruncated`, no more output reaches the screen. A `Drain` that its context ended returns the context's error and leaves the pump running.
- A stalled `RawLog` write holds the output pump, and the drains after an exit and `Close` wait on it without these bounds.
- The PTY is opened in `open_linux.go` and `open_darwin.go`. `Open`, `Start` and `PendingInput` return `ErrUnsupported` on Windows and on other Unix systems, and `Signal`, `Kill` and `Close` also return it on Windows.

## In-process programs (package `pipeterm`)

`pipeterm.New` runs a program as a goroutine of the test process. Its output is not piped: each write goes into the `Screen` before the write returns, so a snapshot taken after a write sees it. Its input is a pipe. It cannot be signaled or killed; a program that must stop does so through its own context. `Run` may be called once and not after `Close`; a `Close` before `Run` releases the input's read end. On Windows an anonymous pipe has no write deadline, so `WriteContext` blocks on a full input pipe until the program reads it, whatever its context does.

A program's write is a frame boundary (see above), so a prompt is a frame as soon as its write returns. A ptyterm program has no such boundary: a PTY read can split a write, so ptyterm waits for a quiet gap.

Drive a Go test's program through `termtest`:

```go
pt, err := pipeterm.New(40, 5, termemu.WithLFMapping())
require.NoError(t, err)
pt.Run(func() error { _, err := io.WriteString(pt.Output(), "Name: "); return err })
s := termtest.New(t, pt, pt.Raw, nil, driver.Options{})
s.WaitForScreen("Name:")
```

A nil closer closes the terminal at cleanup, since the terminal is an `io.Closer`. `termtest.Session.Type` and `Key` fail the test when the driver reports an error, including a write to a program that has returned.

## Tape

[tape/doc.go](tape/doc.go) defines the grammar: every command, its arguments and its flags. [acceptance/selftest/ptytest](../../acceptance/selftest/ptytest) runs every command and flag, and a golden shows a flag's effect where the effect is on screen. Timing rules that a golden cannot show are tested with fake time in `driver`'s tests. A short tape looks like this:

```
wait "profile name"
key Enter
settle
type "n"
key Enter
expect-exit 0
```

It waits for the prompt, answers it with Enter, waits for the screen to settle, types `n` and presses Enter, then checks that the program exits with status 0.

## Testing a change

```bash
go test -race -count=5 ./libs/termemu/...
go test ./acceptance -run 'TestAccept/^selftest$/^ptytest$' -count=1
```

A change to the grammar, a flag or a timing rule updates `tape/doc.go` or `driver/doc.go`, the selftest and the ptytest README together. A change to the screen needs a chunk-invariance test in `chunk_test.go`.
