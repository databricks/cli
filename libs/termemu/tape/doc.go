// Package tape parses and runs tape scripts: line-oriented scripts that type
// into a terminal program, wait for what it shows, and check how it exits.
//
// Layering: tape imports only termemu and the standard library. The program is
// reached through the Terminal interface, so the PTY implementation is supplied
// by the caller, and results go to a Sink, which the caller also supplies.
//
// Grammar: one command per line. Blank lines are ignored. Words are separated
// by spaces or tabs. A '#' that starts a word begins a comment that runs to the
// end of the line. An unquoted word is literal. Double quotes take Go escapes
// (\r \n \t \x1b \\ \" and so on) and single quotes are literal; quoted and
// unquoted pieces with no space between them form one word. An unquoted word
// that starts with "--" is a flag. A flag is boolean unless the command takes a
// value for it, and it may appear anywhere after the command name. Quoted words
// are always arguments, so "--x" can be typed.
//
//	type "text"                                    write bytes verbatim; no Enter is added
//	key NAME [N]                                   press a named key N times (default 1), see termemu.Key
//	wait "text" [--history] [--timeout D]          until the visible screen contains text
//	wait-not "text" [--timeout D]                  until the visible screen no longer contains text
//	wait-regex "re" [--history] [--timeout D]      until an RE2 pattern matches the joined text
//	settle [D] [--max D]                           until the screen has not changed for D
//	snapshot [NAME] [--now] [--all]                settle (unless --now), then capture; --now flushes the trailing run first
//	resize COLS ROWS                               change the terminal size
//	signal INT|TERM|HUP|WINCH|KILL                 send a signal to the program
//	eof                                            write the VEOF byte (Ctrl-D)
//	sleep D                                        fixed delay; prefer wait or settle
//	wait-exit [--timeout D]                        wait for exit and report the status
//	expect-exit N [--timeout D]                    wait-exit, then fail unless the code is N
//	expect-signal INT|TERM|HUP|KILL [--timeout D]  wait-exit, then fail unless killed by that signal
//
// Durations use Go syntax (500ms, 10s). A settle's --max must be longer than its
// window, since the maximum ends the settle before the window can, and without
// --max its bound is 5s or twice the window, whichever is larger. A snapshot
// without NAME is named 01, 02, ... in the order of the
// unnamed snapshots; names must be unique. Trailing spaces are dropped from a
// wait or wait-not text, because rows are read without them: wait "$ " looks
// for "$". A text that is empty after that is an error. The regexp of
// wait-regex is used as written.
//
// Semantics. wait matches the visible screen because that is what a user sees
// now; text that scrolled away minutes ago would make a pass meaningless. Use
// --history for output that may already have scrolled off. A wait returns at
// the first boundary frame whose text matches. A boundary frame is one that no
// write, flush or resize has changed for FrameGap (20ms by default), with no
// trailing run held back. An identical redraw counts as a change. A program
// draws each frame in several writes, so the text can appear on a half-drawn
// frame, and the gap lets the frame finish before it is read. The gap is
// shorter than a spinner's period, so waiting for text that is already shown
// costs one gap, not a period. A frame that is still changing is never matched,
// not even the first one the wait looks at. A program that writes more often
// than FrameGap and never leaves a gap has no boundary frame. Printable text at
// the end of a write is held for the hold gap (20ms), so the first boundary
// after such a write is FrameGap plus the hold gap later, and a program that
// never leaves that quiet stretch has no boundary either. After NoFrameTimeout
// (2s) the wait fails with a "no frame boundary" error. snapshot --now does not
// wait for a boundary: it flushes the held run and captures the screen then. A
// snapshot after the wait takes its own capture and settles first, so it can
// show a later frame than the one the wait matched. wait-not and wait-regex
// follow the same rule.
//
// type writes its text at once. Some CLI prompts discard input that arrives in
// a short window after the question is printed: the auto-install question does
// so for 300ms (typedAheadWindow in cmd/aitools). A wait for the question's
// text is not enough there, because it returns after one frame gap. Put a
// settle longer than that window between the wait and the type, such as
// settle 1s: the default 300ms settle can return inside the window, so it does
// not clear it. A key sends bytes through the terminal, so in cooked mode
// Ctrl-C becomes SIGINT for the foreground group, while signal INT sends the
// signal directly regardless of mode. If the tape never waits for the exit, the
// runner waits for it at the end, and a program still running after the exit
// timeout is killed and the run fails. Nothing is captured at the end of the
// tape; take an explicit snapshot before expect-exit to see the final screen.
//
// Exit and output. The exit status is reported at an exit command, at the
// implicit wait at the end of the tape, or in a failure report when the program
// had already exited. A program still running when a wait fails reports no
// status. The output that follows the exit is drained under the Terminal's own
// bounds, not the exit timeout. When the drain gives up, the status is reported
// first and a note follows it. The note does not fail the run.
//
// Timing. Printable text at the end of the output is held until the output has
// been silent for 20 ms (the session's hold gap). The frame that shows it is a
// boundary one FrameGap, also 20 ms, after that flush. So a wait on a prompt
// that has no newline returns about 40 ms after the prompt is written, if the
// program then stays silent. When the PTY ends (EOF or EIO) the run is flushed
// at once, and the wait returns one FrameGap after that. The Esc delay, 100 ms
// after a lone Esc, is a third constant with another purpose: it reduces the
// chance that the program reads the Esc and the next bytes in one read, which
// bubbletea would decode as Alt-modified keys. It does not prevent that read.
// The three defaults are independent. A value split by a pause longer than the
// hold gap is not replaced.
//
// Sanitization. A test's replacements can be applied to the screen before it
// lays text out, through termemu.WithTextFilter, so a replaced value wraps and
// aligns as its replacement. The filter keeps state when a replacement numbers
// its distinct values across the run, so the numbers are the same on the screen
// and in the image. The runner needs no change for this. The hold gap above is
// the only part of that path the runner has to know about.
//
// Ownership. The runner drives a Terminal but never closes it: whoever started
// the program closes it. When the runner gives up on the program, because an
// exit wait ran out of time or the run's context ended, it kills the program
// and waits up to two seconds for the exit and its output, so the failure
// report shows the final screen. A run whose context ends stops before its next
// command.
package tape
