//go:build unix

package ptyterm

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/databricks/cli/libs/termemu"
)

// termGrace is how long Close gives the process group to exit after SIGTERM.
const termGrace = time.Second

// groupKill sends a signal to a process group. It is a variable so that a test
// can record the signals Close sends.
var groupKill = syscall.Kill

// drainIdle is how long output may stay silent after the child exits before
// the drain gives up. A grandchild that inherited the terminal (a telemetry
// uploader, say) would otherwise keep the output open forever.
const drainIdle = 2 * time.Second

// drainLimit ends the drain this long after the exit even if output keeps
// arriving, so a chatty grandchild cannot hold Wait forever. It is a variable only
// so that a test can shorten it. Start copies it into the session, so changing it
// does not affect a session that is already running.
var drainLimit = 10 * time.Second

// childSignals are the signals whose dispositions the child starts with. A
// terminal test relies on them, and the harness may have inherited them as
// ignored: a command backgrounded from a non-interactive shell starts with INT
// and QUIT ignored, and an ignored disposition survives exec.
var childSignals = []os.Signal{syscall.SIGINT, syscall.SIGQUIT, syscall.SIGHUP, syscall.SIGTERM, syscall.SIGPIPE}

// Start runs argv on a new PTY whose output is rendered into a Screen. The
// child becomes a session leader with the PTY as its controlling terminal.
// Canceling ctx kills the child and its process group, but does not release the
// PTY: Close is still required.
//
// Concurrent calls to Start run their exec one at a time. The signal setup that
// gives the child its defaults changes process-wide state, so only one start may
// hold it (see withDefaultSignals). On darwin the open of /dev/ptmx also takes
// turns (see ptmxOpenMu). The rest of Start runs in parallel.
func Start(ctx context.Context, argv []string, opts Options) (*Session, error) {
	if len(argv) == 0 {
		return nil, errors.New("ptyterm: Start needs a command")
	}
	cols, rows := opts.Cols, opts.Rows
	if cols == 0 {
		cols = DefaultCols
	}
	if rows == 0 {
		rows = DefaultRows
	}
	if err := checkSize(cols, rows); err != nil {
		return nil, err
	}
	term := opts.Term
	if term == "" {
		term = defaultTerm
	}
	env := opts.Env
	if env == nil {
		// The inherited TERM must not win over Term, so it is dropped here. A
		// shell exports COLUMNS and LINES with its own window's size, so they are
		// set to the PTY's, after the inherited values so that they win.
		env = slices.DeleteFunc(os.Environ(), isTermVar)
		env = append(env, "COLUMNS="+strconv.Itoa(cols), "LINES="+strconv.Itoa(rows))
	}
	if !slices.ContainsFunc(env, isTermVar) {
		// Clip keeps the append from writing into the caller's spare capacity.
		env = append(slices.Clip(env), "TERM="+term)
	}

	ptm, slave, err := Open(cols, rows)
	if err != nil {
		return nil, err
	}
	master, err := pollableMaster(ptm)
	if err != nil {
		_ = ptm.Close()
		_ = slave.Close()
		return nil, err
	}
	replies, err := pollableMaster(ptm)
	if err != nil {
		_ = master.Close()
		_ = ptm.Close()
		_ = slave.Close()
		return nil, err
	}

	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Env = env
	cmd.Dir = opts.Dir
	// Ctty 0 is the child's stdin, which is the slave.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	cmd.Stdin = slave
	cmd.Stderr = slave
	cmd.Stdout = slave
	if opts.Stdout != nil {
		cmd.Stdout = opts.Stdout
	}
	s := &Session{
		holdGap:    defaultHoldGap,
		drainLimit: drainLimit,
		cmd:        cmd,
		ptm:        ptm,
		slave:      slave,
		master:     master,
		replies:    replies,
		writeSem:   make(chan struct{}, 1),
		rawLog:     opts.RawLog,
		pumpDone:   make(chan struct{}),
		exited:     make(chan struct{}),
	}
	// exec calls Cancel once ctx ends. It kills the group, so cancellation
	// reaches the same processes as Signal(os.Kill).
	cmd.Cancel = s.cancelGroup
	if err := withDefaultSignals(cmd.Start); err != nil {
		_ = replies.Close()
		_ = master.Close()
		_ = ptm.Close()
		_ = slave.Close()
		return nil, err
	}
	tail := termemu.NewTail(rawTailSize)
	s.screen = termemu.NewScreen(cols, rows, termemu.WithReplies(replies), termemu.WithRawLog(tail),
		termemu.WithDefaultColors(opts.Foreground, opts.Background))
	s.tail = tail
	s.closeFn = sync.OnceValue(s.teardown)
	go s.pump()
	go s.reap()
	return s, nil
}

// signalMu serializes withDefaultSignals. It guards the window only: the rest of
// Start, including waiting on the child, does not hold it.
var signalMu sync.Mutex

// withDefaultSignals runs start, which execs the child, so that the child gets
// the default disposition for childSignals whatever the parent inherited.
//
// exec resets a caught signal to its default action and keeps an ignored one
// ignored (https://pubs.opengroup.org/onlinepubs/9699919799/functions/exec.html).
// So only a signal the parent ignores needs work: Notify makes the runtime catch
// it while start runs, and exec then resets it to the default. Other signals'
// dispositions are left alone, so a parent's handler sees a signal that arrives
// during start as it would otherwise, and nothing is re-sent.
//
// The parent's ignores go back before Stop. Stop can drop the last subscription,
// and until Ignore runs the parent's ignored signal would have the default action,
// so a signal arriving then would end the parent. A signal that arrives during
// start is dropped with the others, which is what the ignore would have done.
// The semantics of Notify, Stop and Ignore are in https://pkg.go.dev/os/signal.
//
// exec also keeps the signal mask, and the Go runtime keeps some inherited
// blocks, SIGPIPE among childSignals (it unblocks INT, QUIT, HUP and TERM at
// startup). os/exec has no option for the child's mask, but the runtime saves
// the forking thread's live mask before fork and the child restores it
// (syscall_runtime_BeforeFork), so start runs on a locked thread with no signal
// blocked, as a child of a fresh terminal session would start. A signal blocked
// and pending in the parent can be delivered to that thread while start runs.
func withDefaultSignals(start func() error) error {
	// Two starts overlapping here can each read the other's half-finished
	// disposition: one stops handling a signal while the other reads it as
	// ignored, and restores that ignore for a child that then inherits it. The
	// lock covers the whole window, including the restore.
	signalMu.Lock()
	defer signalMu.Unlock()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	restoreMask, err := clearThreadMask()
	if err != nil {
		return err
	}
	defer restoreMask()
	var ignored []os.Signal
	for _, sig := range childSignals {
		if signal.Ignored(sig) {
			ignored = append(ignored, sig)
		}
	}
	if len(ignored) == 0 {
		return start()
	}
	// The channel is never read: the signals it catches are the ones the parent
	// ignores, and the restored ignore drops them.
	c := make(chan os.Signal, 1)
	signal.Notify(c, ignored...)
	err = start()
	signal.Ignore(ignored...)
	signal.Stop(c)
	return err
}

func isTermVar(kv string) bool {
	return strings.HasPrefix(kv, "TERM=")
}

// pollableMaster returns a handle on the PTY master that the runtime poller
// watches. A read blocked on a blocking descriptor ignores read deadlines, so
// the drain could not be cut off and Close could not wake the pump. The handle
// is a dup, so it shares the open file description and its O_NONBLOCK flag.
// The master ptm stays open for Resize until teardown.
//
// Fd switches the original to blocking mode and stops SetDeadline working on
// it (https://pkg.go.dev/os#File.Fd). The flag is set after Fd, and the
// deadlines go on the dup.
func pollableMaster(ptm *os.File) (*os.File, error) {
	fd, err := unix.FcntlInt(ptm.Fd(), unix.F_DUPFD_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	if err := unix.SetNonblock(fd, true); err != nil {
		_ = unix.Close(fd)
		return nil, err
	}
	f := os.NewFile(uintptr(fd), ptm.Name())
	// Without deadlines the fallback closes the master at the child's exit, and
	// every session would then report truncated output. Failing here reports the
	// platform problem at Start instead.
	if err := f.SetReadDeadline(time.Time{}); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("ptyterm: PTY master does not support read deadlines: %w", err)
	}
	// WriteContext ends a write blocked on a full input queue with a write
	// deadline, so the master must support those too.
	if err := f.SetWriteDeadline(time.Time{}); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("ptyterm: PTY master does not support write deadlines: %w", err)
	}
	return f, nil
}

// pump copies PTY output into the screen until the PTY ends. The master read
// fails with EIO once every slave descriptor is closed, which is the normal
// end. The drain's deadline ends the pump as a timeout, which means the terminal
// stayed open after the exit. Any other error ends the pump as a read failure,
// unless Close stopped the pump first. The two are kept apart, because a read
// failure says nothing about whether the terminal stayed open.
//
// Each read has a deadline of holdGap. A timeout means the output has been
// silent that long, so the held grapheme is committed with Flush and the read is
// armed again, before and after the exit alike. The timeout is not output, so it
// does not count toward the drain. After the exit the drain also ends at
// drainEnd, a silence bound measured from the last output, so the read that
// reaches it ends the pump.
func (s *Session) pump() {
	defer close(s.pumpDone)
	buf := make([]byte, 32<<10)
	for {
		s.armReadDeadline()
		n, err := s.master.Read(buf)
		if n > 0 {
			s.ingestOutput(buf[:n])
			s.outputSeen()
		}
		if err != nil {
			if s.timeoutResumes(err) {
				s.screen.Flush()
				continue
			}
			if !s.isStopping() {
				switch {
				case errors.Is(err, io.EOF), errors.Is(err, unix.EIO):
				case errors.Is(err, os.ErrDeadlineExceeded):
					s.truncated = true
				default:
					s.readErr = err
				}
			}
			// The output has ended, so the held grapheme is final.
			s.screen.Flush()
			return
		}
	}
}

// timeoutResumes reports whether the pump goes on after a read failed. A
// timeout is a hold-gap tick, before the exit or during the drain, and a
// timeout on a deadline that was re-armed after the read began is stale: all
// resume. A timeout at or after drainEnd ends the pump, as does any other error.
func (s *Session) timeoutResumes(err error) bool {
	if !errors.Is(err, os.ErrDeadlineExceeded) {
		return false
	}
	s.readMu.Lock()
	defer s.readMu.Unlock()
	if s.stopping {
		return false
	}
	now := time.Now()
	if now.Before(s.deadline) {
		return true
	}
	return s.exitedAt.IsZero() || now.Before(s.drainEnd)
}

// ingestOutput renders p into the screen, which also keeps the tail. RawLog is
// written after ingest is released, so a slow writer cannot stall Resize. It is
// not on the screen's raw log, because that write runs under ingest. It is still
// written on the pump, so a blocked write holds the pump; see Options.RawLog.
func (s *Session) ingestOutput(p []byte) {
	s.ingest.Lock()
	// Screen fails only after Close, and Close waits for the pump to end first.
	_, _ = s.screen.Write(p)
	s.ingest.Unlock()

	if s.rawLog != nil {
		// A failing debug log must not stop the pump, which would stall the child.
		// The first error is kept for Drain, and later ones are dropped.
		if _, err := s.rawLog.Write(p); err != nil {
			s.rawMu.Lock()
			if s.rawErr == nil {
				s.rawErr = err
			}
			s.rawMu.Unlock()
		}
	}
}

// childExited starts the drain clock. reap calls it once the child has exited.
func (s *Session) childExited() {
	s.readMu.Lock()
	defer s.readMu.Unlock()
	s.exitedAt = time.Now()
	s.quietFrom = s.exitedAt
	// The drain end is set under the same lock as the exit time. A read that
	// times out between two locks would see an exit with no drain end, and the
	// pump would end as truncated.
	s.armReadDeadlineLocked()
}

// outputSeen restarts the drain's silence bound. The pump calls it after
// ingesting output, not before, so time spent in ingestOutput is not counted.
// Counting it would truncate healthy output: the kernel can hold tens of
// kilobytes after the writer exits, and parsing them under -race takes about a
// second.
func (s *Session) outputSeen() {
	s.readMu.Lock()
	defer s.readMu.Unlock()
	s.quietFrom = time.Now()
}

// armReadDeadline bounds the next master read by holdGap, so a silent stretch
// ends the read and the pump flushes the screen. Once the child has exited the
// drain also ends at drainEnd, which is drainIdle after the last output and no
// later than drainLimit after the exit. The deadline is the earlier of the two.
func (s *Session) armReadDeadline() {
	s.readMu.Lock()
	defer s.readMu.Unlock()
	s.armReadDeadlineLocked()
}

// armReadDeadlineLocked is armReadDeadline for a caller that holds readMu.
func (s *Session) armReadDeadlineLocked() {
	if s.stopping {
		return
	}
	deadline := time.Now().Add(s.holdGap)
	if !s.exitedAt.IsZero() {
		s.drainEnd = s.quietFrom.Add(drainIdle)
		if limit := s.exitedAt.Add(s.drainLimit); limit.Before(s.drainEnd) {
			s.drainEnd = limit
		}
		if s.drainEnd.Before(deadline) {
			deadline = s.drainEnd
		}
	}
	s.deadline = deadline
	// pollableMaster checked at Start that deadlines work, and the master stays open
	// until the pump has ended, so the call cannot fail here.
	_ = s.master.SetReadDeadline(deadline)
}

// stopPump makes the pump end at its next read, or wakes the read it is blocked
// in. The deadline is already past, so later reads fail at once too. It runs
// under readMu, so it must not close the master: os.File.Close waits for a read
// in progress, and that read needs readMu to finish.
func (s *Session) stopPump() {
	s.readMu.Lock()
	defer s.readMu.Unlock()
	s.stopping = true
	// The master is still open, see armReadDeadline.
	_ = s.master.SetReadDeadline(time.Now())
}

func (s *Session) isStopping() bool {
	s.readMu.Lock()
	defer s.readMu.Unlock()
	return s.stopping
}

// waitErrFor returns the error from Wait that is a failure to wait for the child.
// An *exec.ExitError is the child's exit, which has its own status. exec reports
// the context's error when its Cancel KILL succeeds, and a kill of a child that
// has exited but is not yet reaped succeeds, so a clean exit can come back with
// the context's error. That is not a failure, and the exit status is the answer.
func waitErrFor(err error) error {
	if _, isExit := errors.AsType[*exec.ExitError](err); isExit {
		return nil
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return nil
	}
	return err
}

// reap waits for the child and starts the drain clock. It runs even if the
// caller never calls Wait, so the child never stays a zombie. It does not join
// the pump: Wait must not wait for output, and Drain does that.
func (s *Session) reap() {
	waitErr := s.cmd.Wait()
	// The group ID is the leader's PID, which the kernel can give to another group
	// once Wait collects the leader. The flag is set as soon as Wait returns, so no
	// signal by ID is sent after it. Between the collection and that return a Close
	// can still signal by ID; that window is the residual risk noted at signalGroup.
	s.readMu.Lock()
	s.leaderReaped = true
	s.readMu.Unlock()
	s.waitErr = waitErrFor(waitErr)
	// The parent's slave stays open until the child has exited. A child that
	// closes its stdio and reopens /dev/tty while it runs would otherwise leave no
	// slave open, so the master would report EIO and the pump would end before the
	// child's output. Closing it here, once the child is gone, is what lets the
	// master see EIO at the normal end of output.
	_ = s.slave.Close()
	// Wait leaves ProcessState nil when it fails before it collects the child, such
	// as ECHILD when SIGCHLD is ignored. There is no exit status then, and waitErr
	// is the error Wait returns.
	if ps := s.cmd.ProcessState; ps != nil {
		s.status = harnessStatus(exitStatus(ps), harnessSent{
			term: s.harnessTerm.Load(), kill: s.harnessKill.Load(),
			callerTerm: s.callerTerm.Load(), callerKill: s.callerKill.Load(),
		})
	}
	s.reapedAt = time.Now()
	close(s.exited)
	s.childExited()
}

// Signal delivers sig to the child. SIGKILL goes to the child's whole process
// group, so its background jobs die with it. Any other signal goes to the
// child's PID alone. A keyboard Ctrl-C reaches the foreground group instead:
// write 0x03 with Write to get that behavior.
func (s *Session) Signal(sig os.Signal) error {
	if sig == os.Kill {
		return sendMarked(&s.callerKill, s.killGroup)
	}
	if sig == syscall.SIGTERM {
		return sendMarked(&s.callerTerm, func() error { return s.cmd.Process.Signal(sig) })
	}
	return s.cmd.Process.Signal(sig)
}

// sendMarked sets mark, then runs send. Setting it first means a reap that sees
// the signal's effect also sees the mark. The mark is cleared if send fails and no
// earlier send set it, since then the signal never reached the child.
func sendMarked(mark *atomic.Bool, send func() error) error {
	wasSet := mark.Swap(true)
	err := send()
	if err != nil && !wasSet {
		mark.Store(false)
	}
	return err
}

// Kill is the harness's SIGKILL to the child's process group, sent when a run
// tears a program down. Unlike Signal(os.Kill), which the caller asked for, the
// status it leaves is marked Killed.
func (s *Session) Kill() error {
	return sendMarked(&s.harnessKill, s.killGroup)
}

// killGroup sends SIGKILL to the child's process group, whose ID is the leader's
// PID. Once the leader is reaped nothing is sent, see signalGroup.
func (s *Session) killGroup() error {
	return s.signalGroup(syscall.SIGKILL)
}

// cancelGroup is exec's Cancel: the run's context ended, so the harness kills the
// group with KILL. The mark is set before the kill, so the reap that follows sees
// it. It is cleared if nothing was signaled, because then the program ended on
// its own.
func (s *Session) cancelGroup() error {
	return sendMarked(&s.harnessKill, s.killGroup)
}

// signalGroup sends sig to the child's process group, but only while the leader
// is not reaped. A leader that has exited but not been collected still holds its
// PID, so the group ID is still the child's. Once it is collected the ID can name
// an unrelated group, and a signal by it would hit that group. The result is
// os.ErrProcessDone when nothing was sent for that reason, or when the kernel
// reports the group empty (ESRCH).
//
// The residual risk is the window in reap between the kernel collecting the leader
// and the flag being set. Closing it needs a wait that observes the exit without
// collecting the leader, such as waitid with WNOWAIT, which x/sys/unix does not
// provide on darwin.
func (s *Session) signalGroup(sig syscall.Signal) error {
	s.readMu.Lock()
	defer s.readMu.Unlock()
	if s.leaderReaped {
		return os.ErrProcessDone
	}
	err := groupKill(-s.cmd.Process.Pid, sig)
	if errors.Is(err, syscall.ESRCH) {
		return os.ErrProcessDone
	}
	return err
}

// Close stops the child and releases the PTY. While the child runs, it sends
// SIGTERM to the child's process group, and SIGKILL to the group if the child is
// still running after termGrace. Output still in flight is discarded, and Close
// returns once the pump has stopped. Calling Close again returns the first result.
//
// Once the child is reaped, Close sends nothing: see signalGroup. A process that
// outlives the child is then not signaled, and the drain bounds decide when its
// output stops being read.
func (s *Session) Close() error {
	return s.closeFn()
}

func (s *Session) teardown() error {
	_ = sendMarked(&s.harnessTerm, func() error { return s.signalGroup(syscall.SIGTERM) })
	// The grace runs from the TERM. A leader that exits within it needs no KILL,
	// and the members it leaves are not signaled after that, see signalGroup.
	grace := time.NewTimer(termGrace)
	defer grace.Stop()
	select {
	case <-s.exited:
	case <-grace.C:
		// A leader that ignores TERM keeps running, and waiting for it below would
		// hang, so KILL follows the grace period.
		_ = sendMarked(&s.harnessKill, s.killGroup)
	}
	<-s.exited

	s.stopPump()
	<-s.pumpDone
	s.screen.Flush()
	err := s.master.Close()
	_ = s.ptm.Close()
	s.screen.Close()
	_ = s.replies.Close()
	return err
}

// harnessSent records the signals sent to the child: term and kill by the
// harness, callerTerm and callerKill by the caller through Signal.
type harnessSent struct {
	term, kill             bool
	callerTerm, callerKill bool
}

// harnessStatus marks status as the harness's kill when the leader died of a
// signal the harness sent: TERM from Close or teardown, or KILL from a canceled
// run. The signal is matched, not just the sending: a leader that died of TERM
// after the harness sent only KILL did not die of the harness's kill. A signal
// the caller also sent is not the harness's, even when the harness sent it too,
// because the caller asked for it. A leader that exited on its own just before
// the kill landed keeps its own status, because the kill did not decide how it
// ended. The group kill and the leader's exit race, so the status is what
// decides, not the timing.
func harnessStatus(status termemu.ExitStatus, sent harnessSent) termemu.ExitStatus {
	killedByHarness := (sent.kill && !sent.callerKill && status.Signal == os.Kill) ||
		(sent.term && !sent.callerTerm && status.Signal == syscall.SIGTERM)
	if killedByHarness {
		status.Killed = true
	}
	return status
}

func exitStatus(ps *os.ProcessState) termemu.ExitStatus {
	if ws, ok := ps.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return termemu.ExitStatus{Signal: ws.Signal()}
	}
	return termemu.ExitStatus{Code: ps.ExitCode()}
}
