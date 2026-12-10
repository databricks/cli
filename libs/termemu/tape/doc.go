// Package tape parses and runs tape scripts: line-oriented scripts that type
// into a terminal program, wait for what it shows, and check how it exits.
//
// Layering: tape parses a script and runs each command as one call on a
// driver.Driver, which owns the rules that decide when a step has happened (see
// package driver). The Runner adds what a tape has and a Go test does not: the
// snapshots it emits to a Sink, the steps shown with each snapshot, the exit
// lines, and the failure report. The program is reached through driver.Terminal,
// so the PTY implementation is supplied by the caller, and results go to a Sink,
// which the caller also supplies.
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
// without NAME is named 01, 02, ... in the order of the unnamed snapshots; names
// must be unique. Trailing spaces are dropped from a wait or wait-not text, because
// rows are read without them: wait "$ " looks for "$". A text that is empty after
// that is an error. The regexp of wait-regex is used as written.
//
// wait matches the visible screen, because that is what a user sees now; use
// --history for output that may already have scrolled off. A snapshot after a wait
// takes its own capture and settles first, so it can show a later frame than the
// one the wait matched. Nothing is captured at the end of the tape; take an
// explicit snapshot before expect-exit to see the final screen. If the tape never
// waits for the exit, the runner waits for it at the end, as wait-exit does.
//
// The timing of each command (what counts as a frame, how long a wait or settle
// may run, and what a drain after an exit does) is the driver's, and the runner
// does not add to it. Its tests are in package driver. The runner owns what a
// failure reports: the screen taken at the failure, the note for a truncated drain,
// and the kill of a program whose exit wait timed out or whose run's context ended.
// Those are in package tape's runner tests.
//
// Type writes its text at once. Some CLI prompts discard input that arrives in a
// short window after the question is printed: the auto-install question does so
// for 300ms (typedAheadWindow in cmd/aitools). A wait for the question's text is
// not enough there, because it returns after one frame gap. Put a settle longer
// than that window between the wait and the type, such as settle 1s: the default
// 300ms settle can return inside the window, so it does not clear it.
//
// A key sends bytes through the terminal, so in cooked mode Ctrl-C becomes SIGINT
// for the foreground group, while signal INT sends the signal directly regardless
// of mode.
//
// Replacements. The screen shows the program's output as the program drew it, so
// a wait or snapshot sees the raw values. The acceptance harness replaces the text
// of the golden after the run, so the golden shows placeholders. The runner does
// nothing for this. The SVG sink (NewSVGSink) writes the same screens as images,
// which the harness replaces the same way; a value that the image splits by a style
// change is not replaced (see the ptytest README).
//
// Recording. A snapshot's name is also a mark in Options.Recorder, when one is set,
// so a recording of the run labels each captured frame.
//
// Ownership. The runner drives a Terminal but never closes it: whoever started the
// program closes it. When the run gives up on the program, because an exit wait ran
// out of time or the run's context ended, it kills the program and waits up to two
// seconds for the exit and its output, so the failure report shows the final screen
// and a program that ignores the kill cannot hold the run open. A run whose context
// ends stops before its next command.
package tape
