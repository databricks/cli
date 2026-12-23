// Package ptyterm runs a program on a pseudo-terminal and feeds what the
// program prints into a termemu.Screen, so a test can read the screen the way
// a user would see it.
//
// Layering: ptyterm imports termemu and golang.org/x/sys/unix only. It never
// imports the tape package, and it never imports testing; its tests keep their
// t-aware helpers in their own test files.
//
// The child is made a session leader and gets the PTY as its controlling
// terminal. Without that, the Ctrl-C byte would not raise SIGINT in cooked
// mode, and programs that query the terminal (termenv checks for a controlling
// terminal before asking for the background color) would take their
// non-terminal path. Bytes sent with Session.Write reach the foreground process
// group, as keyboard input does. Session.Signal sends to the child's PID alone,
// except SIGKILL, which goes to the whole process group.
//
// On Unix the child also starts with the default disposition for INT, QUIT, HUP,
// TERM and PIPE, whatever the parent inherited. A command backgrounded from a
// non-interactive shell inherits INT ignored, and an ignored disposition
// survives exec, so a signal test would otherwise see the child ignore the
// signal. The mechanism is in withDefaultSignals in session_unix.go.
package ptyterm

// Drain bounds. After the child exits, Session.Drain reads the PTY until it
// ends, or until drainIdle (2s) has passed with no output after the exit, or
// until drainLimit (10s) after the exit, whichever comes first
// (session_unix.go). Each read waits at most holdGap, so the bounds are checked
// at that rate. If the drain gives up, the report prints the exit status and
// then a truncation note, and the run does not fail because of the note. The
// bounds cover PTY reads only. A RawLog write that blocks holds the output pump,
// and the drain after an exit and Close wait on that pump without these bounds,
// so a writer that never returns can block them. A forced teardown, an exit wait
// that times out or a canceled run, gives the kill's Wait and Drain one shared
// deadline of teardownWait (2s, tape/runner.go).

// Signal dispositions. withDefaultSignals gives the child default dispositions
// for INT, QUIT, HUP, TERM and PIPE. exec resets a caught signal to its default
// and keeps an ignored one ignored, so the harness subscribes only to the signals
// its own process ignores while the child execs, and restores the ignores after.
// Every other signal is left to the parent's disposition, so a parent handler sees
// a signal that arrives during start exactly once, and nothing is re-sent. A
// signal the parent ignores is dropped during the window, as the ignore would drop
// it. A KILL goes to a process group named by its numeric ID, which the kernel can
// reuse once the leader is reaped, so a probe after the reap shows only that some
// group with that ID exists. On Linux the child also starts with no signal
// blocked, since a blocked signal survives exec too; x/sys has no thread mask
// call elsewhere, so other systems pass the parent's mask on.
