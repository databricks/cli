// Package driver runs a program on a Terminal one step at a time: type, key,
// wait, settle, snapshot, resize, signal, and waits for the exit. Each step is a
// method, and the rules that decide when a step has happened live here, so a
// tape and a Go test see the same program the same way.
//
// Layering: driver imports only termemu and the standard library. It defines the
// Terminal interface that ptyterm.Session and pipeterm.Session satisfy, and the
// optional BoundaryReporter extension. It does not import the tape parser, a
// testing package or a Sink. The tape runner calls one Driver method per command
// and reports what it returns (see package tape); termtest wraps a Driver for Go
// tests.
//
// Errors. A method returns its failure as an error and never reports a test
// failure. The errors a caller tests for are exported: WaitTimeoutError,
// ProgramExitedError, ExitTimeoutError, ExitMismatchError, ErrNoFrame,
// ErrStillChanging and ErrHarnessKilled. View captures the screen, with its held
// run as a commit would show it, and the raw tail, which the caller formats. New
// refuses a negative duration, and a call refuses a negative duration or a nil
// predicate; zero selects the default where the call has one.
//
// Frames. A frame is a screen state the program has finished drawing. A wait or
// settle judges only frames, never a screen that is still changing.
//
// On a gapped terminal (ptyterm) a frame is a screen that stays unchanged for
// FrameGap (20ms). A program draws one frame in several writes, so a frame read
// inside the gap can be half drawn. Printable text at the end of the output is
// held until the output has been silent for the hold gap (20ms), which
// termemu.Screen and ptyterm apply, so a prompt without a newline becomes a frame
// about FrameGap plus the hold gap after it is written. A frame that is still
// changing is never matched, not even the first frame a wait looks at. A program
// that writes more often than FrameGap and never leaves a gap has no frame, and
// after NoFrameTimeout (2s) the wait fails with a "no frame boundary" error. Only
// an immediate capture (Snapshot or Preview) reads such a screen.
//
// On a BoundaryReporter terminal (pipeterm) the frame is the screen at the end of
// the program's write, when the write did not end inside an escape sequence,
// control string or UTF-8 sequence (see termemu.Screen.Preview). No gap is waited
// for: the program's writes are whole, and a gap would only delay the frame.
// FrameGap does not apply. A wait with History asks the terminal for the frame with
// its scrollback. A boundary terminal whose program stops inside a sequence fails
// at NoFrameTimeout, as a gapped one does.
//
// Wait returns the first frame whose text matches. A wait with no match fails at
// WaitTimeout (10s by default). A program that exits before the text matches
// ends the wait once its output is drained: the final frame is judged once, and
// the wait fails with the exit status rather than its timeout.
//
// Settle returns once the boundary frames have matched for SettleWindow (300ms),
// and gives up after SettleMax (5s, or twice the window if longer). Quiet is not
// readiness: a program can be quiet while it is still starting. A prompt that
// discards typed-ahead input needs a settle longer than its discard window, see
// the ptytest README.
//
// Exit. WaitExit returns the status without waiting for output, and the caller
// drains the output with Drain after it has reported the status, so a run that
// ends during the drain still shows the status. Drain honors its context and is
// bounded by the Terminal as well. A drain that gives up reports truncation, which
// a caller shows as a note; it does not fail the run.
//
// Ownership. The Driver drives a Terminal but never closes it, and never kills
// the program: whoever started the program closes it. The tape runner decides
// when a run kills a program that is still running, and bounds the drain after
// that kill (see package tape). A method's context bounds it: a canceled context
// ends the step with the context's error, and the program keeps running.
//
// Esc. A write of a lone Esc, by Key or Type, is followed by
// [termemu.EscDisambiguationDelay] before the next write; see the constant for its
// value and why. That lowers the chance that the program reads the Esc and the
// next bytes in one read, which bubbletea would decode as an Alt-modified key; it
// does not prevent that read.
//
// Snapshot names. Snapshot is an immediate capture that commits the held run, as
// the tape's snapshot --now does. SettleSnapshot settles first, as snapshot does.
// Preview is an immediate capture that changes nothing, for a Go caller that reads
// while the program may still write.
//
// Recording. Record subscribes to the screen for the whole run and collects a
// Recording: the frames the screen showed at the points a wait would accept, and the
// input, resizes, signals, exit and marks of the run in full. The Driver writes its
// own steps to the Recorder in Options, and a Go caller or the tape runner stops it
// after the output has drained. A frame is sampled at the default FrameGap (20ms),
// whatever Options.FrameGap is, so a screen that changes without a 20ms pause has
// no frame until it pauses; the recording never
// renders, and the frames are copies taken under the screen's lock.
package driver
