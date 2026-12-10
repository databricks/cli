# libs/termemu

libs/termemu models a terminal screen and drives a program on a pseudo-terminal so a test can read the screen the way a user sees it. Its consumer is the acceptance harness's `ptytest` binary, whose rules for writing terminal tests are in [acceptance/internal/ptytest/README.md](../../acceptance/internal/ptytest/README.md).

| Package | Role |
|---|---|
| `libs/termemu` | Screen over the x/vt emulator: `Snapshot` and its text rendering, key encodings, `ExitStatus`, `Tail`, and the raw log option. |
| `libs/termemu/ptyterm` | Runs a child on a PTY and feeds its output to a `Screen`: start, write, resize, signal, `Wait`, `Drain`, and the environment scrub. |
| `libs/termemu/tape` | The tape DSL, the `Runner` that executes it against a `Terminal` interface, and the text `Sink`. |

## Layering

- Within `libs/termemu`, only the top-level package imports the emulator (`github.com/charmbracelet/x/vt`) and ultraviolet, and converts their types to `Cell`, `Style` and `Color`.
- `ptyterm` imports `termemu` and `x/sys/unix`. It feeds bytes to the `Screen` and interprets no escape sequences. It does not import `tape`. Its `ptytermtest` subpackage holds the helpers that import `testing`.
- `tape` imports only `termemu` and the standard library. It never starts a process: it reaches the program through the `Terminal` interface, which `ptyterm.Session` implements.

## The screen contract

- `Write` feeds bytes to the emulator. A trailing printable grapheme is held until the next write or `Flush` commits it, since a later byte can extend it. An escape or CSI sequence without its final byte is held whole until the byte arrives (`maxHeldEscape`), so every sequence is classified the same however the reads split it. A control string's payload is never held or classified; it reaches the emulator as it arrives.
- `Flush` commits the held grapheme and notifies subscribers if the screen changed. `ptyterm` flushes once output has been idle for the hold gap (20 ms, `defaultHoldGap`). `Snapshot` never commits held text, so a caller that writes in-process calls `Flush` first. `FlushSnapshot` does both under one lock.
- `Snapshot` does not change the screen. `Generation` increases on every non-empty write and every resize, so a waiter can tell whether a snapshot is newer than the last one it read. `Progress` returns the generation and the pending flag without copying the grid.
- `Subscribe` callbacks run after the lock is released, one at a time. Notifications coalesce: at most one is pending.
- The screen answers DSR 6 and OSC 10 and 11 itself (`WithReplies`), so a program that waits for a reply does not stall. A ptyterm session writes the answers on its own descriptor, so a WriteContext deadline for typed input cannot drop one. Replies queue up to 64 KiB (`maxReplyQueue`). Beyond that the oldest whole replies are dropped without a report.
- The screen reports a dark terminal by default, white on black. `WithDefaultColors` changes what OSC 10 and 11 report.
- `WithLFMapping` maps a line feed outside a control string to CR LF before the emulator sees it. The mapping is the screen's, so `CSI 20 l` and `ESC c` do not turn it off, and the raw log keeps the bytes as written.
- Insert mode (`CSI 4 h`) shifts the cells at the cursor right, as xterm does. Before each grapheme the screen sends ICH (`CSI n @`) with the grapheme's cell width, so x/vt does the shift, and a grapheme that does not fit wraps first. A wrap is an index and an absolute column 0, not CR and LF, so origin mode does not apply its top margin twice. The screen sends ICH itself, so the wide glyphs ICH would lose are printed again after it. x/vt reports insert mode and autowrap through its mode callbacks, and `RIS` clears insert mode. REP (`CSI n b`) repeats the last ASCII character through the same path, so each repeat is inserted, not overwritten. Known gap: x/vt keeps a pending wrap through `CSI 1 K` and `CSI 2 K`, but the screen clears it, since it cannot read EL's parameter across writes; a grapheme after those at the margin overwrites the next row instead of shifting it. The sequences the screen keeps the wrap for are `keepsWrapPending`.

## Frames, settle and waits (package `tape`)

- A frame is a screen that stays unchanged for `FrameGap` (20 ms). Only these boundary frames are judged by `wait` and `settle`. A program draws one frame in several writes, so a frame read inside the gap can be half drawn.
- `wait` returns the first boundary frame that matches. If the program writes for `NoFrameTimeout` (2 s) without one, the wait fails with `no frame boundary` (`errNoFrame`). A program that exits ends the wait: once it has exited and its output is drained, the final frame is judged once, and the wait fails with the exit status rather than its timeout.
- `settle` returns once boundary frames have matched for `SettleWindow` (300 ms), and gives up after `SettleMax` (5 s, or twice the window if longer). Quiet is not readiness: a program can be quiet while still starting. A prompt that discards typed-ahead input needs a settle longer than its discard window, such as `settle 1s` for the consent prompt (see the ptytest README, principle 5).

## Process contract (package `ptyterm`)

- The child becomes a session leader with the PTY as its controlling terminal (`Setsid`, `Setctty`), so Ctrl-C written to the PTY raises SIGINT in cooked mode.
- The child starts with default dispositions for INT, QUIT, HUP, TERM and PIPE, whatever the parent inherited (`withDefaultSignals`). Only a signal the parent ignores is touched during start, so a parent's handler sees each signal once.
- The PTY slave stays open in the parent until the child is reaped, so a child that reopens its terminal after closing its stdio keeps its output.
- `Session.Signal` sends to the child's pid, except KILL, which goes to the process group.
- `ScrubEnv` removes the 24 agent-detection variables (`agentEnvVars`) and `COLUMNS` and `LINES`. The `ptytest` binary also pins the color and CI variables.
- `Close` sends TERM to the child's process group while the child runs, and KILL to it if the child is still running after `termGrace` (1 s). A status reaped after a harness kill is marked `Killed`. Once the child is reaped, nothing is sent by group ID, since the ID may then name another group (the one exception is the gap between the kernel collecting the child and `Wait` returning, see `signalGroup`): a process that outlives the child is not signaled, and the drain bounds decide when its output stops. `Signal(os.Kill)` follows the same rule.
- After exit, `Drain` reads the PTY until it ends, until `drainIdle` (2 s) of silence, or until `drainLimit` (10 s) after the exit. A cut-off drain reports `ErrOutputTruncated`, which tape prints as a note.
- The truncation case needs a terminal that outlives its session leader. Linux keeps it open while a descendant holds the slave. darwin revokes the terminal when the leader exits (`VNOP_REVOKE` in xnu's `kern_exit.c`), so the PTY ends at the exit and `Drain` reports nil. The tests that expect truncation are Linux-only; darwin has a variant of the output-after-exit test that checks what still holds there.
- `Wait` returns the status without waiting for output. `Drain` waits for output. Once `Drain` returns nil or `ErrOutputTruncated`, no more output reaches the screen. A `Drain` that its context ended returns the context's error and leaves the pump running.
- A stalled `RawLog` write holds the output pump, and the drains after an exit and `Close` wait on it without these bounds.
- The PTY is opened in `open_linux.go` and `open_darwin.go`. `Open`, `Start` and `PendingInput` return `ErrUnsupported` on Windows and on other Unix systems, and `Signal`, `Kill` and `Close` also return it on Windows.

## Tape

[tape/doc.go](tape/doc.go) defines the grammar: every command, its arguments and its flags. [acceptance/selftest/ptytest](../../acceptance/selftest/ptytest) runs every command and flag, and a golden shows a flag's effect where the effect is on screen. Timing rules that a golden cannot show are tested with fake time in `tape`'s tests. A short tape looks like this:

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

A change to the grammar, a flag or a timing rule updates `tape/doc.go`, the selftest and the ptytest README together. A change to the screen needs a chunk-invariance test in `chunk_test.go`.
