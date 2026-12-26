package tui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/cmdio/teainput"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

// keysExitCtrlC is the number of Ctrl+C presses that end the keys program.
// A single press is recorded like any other key so it can be inspected.
const keysExitCtrlC = 2

// eofQuitDelay gives bubbletea time to deliver the input it buffered before
// EOF; its escape-sequence timeout is 50 ms.
const eofQuitDelay = 200 * time.Millisecond

// keysModel prints one line per key message. It draws nothing itself so the
// output stays a plain log of decoded input. Lines are written directly from
// Update: tea.Println runs its commands concurrently, so the order is not kept.
type keysModel struct {
	out   io.Writer
	eol   string
	ctrlC int
}

func (m *keysModel) Init() tea.Cmd { return nil }

func (m *keysModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	ev, ok := teainput.Decode(msg)
	if !ok {
		return m, nil
	}
	fmt.Fprint(m.out, describeKey(msg, ev)+m.eol)
	if ev.Key == "ctrl+c" {
		m.ctrlC++
		if m.ctrlC >= keysExitCtrlC {
			return m, tea.Quit
		}
	}
	return m, nil
}

func (m *keysModel) View() tea.View { return tea.NewView("") }

// describeKey prints the message bubbletea delivered next to the event the
// models see, so a decoding difference shows on the same line.
func describeKey(msg tea.Msg, ev teainput.Event) string {
	if k, ok := msg.(tea.KeyPressMsg); ok {
		return fmt.Sprintf("key=%q code=%U mod=%d text=%q decoded=%q text=%q",
			k.String(), k.Code, k.Mod, k.Text, ev.Key, ev.Text)
	}
	return fmt.Sprintf("paste text=%q decoded=%q", ev.Text, ev.Key)
}

func newKeysCmd() *cobra.Command {
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:   "keys",
		Short: "Print each key message bubbletea decodes from stdin",
		Long: `Print one line per key message that bubbletea decodes from stdin.

Runs the program the way cmdio's prompts run theirs, so the output shows how
this terminal encodes Esc, Alt+x, Shift+Enter, Ctrl+H vs Backspace, AltGr and
bracketed paste, with the same keyboard protocols enabled. Exits on two Ctrl+C presses, when stdin ends, or after --timeout.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			in := cmd.InOrStdin()
			out := cmd.ErrOrStderr()
			// SIGTERM and SIGINT take the normal return path so the terminal is
			// restored. Typed Ctrl+C is not a signal here: raw mode clears ISIG.
			signals := make(chan os.Signal, 1)
			signal.Notify(signals, syscall.SIGTERM, syscall.SIGINT)
			defer signal.Stop(signals)
			return runDecodedKeys(cmd.Context(), in, out, timeout, signals)
		},
	}
	cmd.Flags().DurationVar(&timeout, "timeout", 0, "exit after this duration (0 waits for Ctrl+C)")
	cmd.PreRunE = func(cmd *cobra.Command, args []string) error {
		if timeout < 0 {
			return fmt.Errorf("--timeout must not be negative, got %s", timeout)
		}
		return nil
	}
	return cmd
}

// rawInputFile returns stdin as a file when it is a terminal. bubbletea puts
// that file in raw mode, which is why output needs "\r\n". An MSYS2 pty pipe
// counts as a terminal for cmdio but can't be put in raw mode, so this asks the
// file itself.
func rawInputFile(in io.Reader) (*os.File, bool) {
	f, ok := in.(*os.File)
	return f, ok && term.IsTerminal(int(f.Fd())) //nolint:forbidigo // raw mode needs a real terminal, not what cmdio counts as one
}

// runDecodedKeys runs the bubbletea program through cmdio.NewTeaProgram, so
// it gets the quit guard, environment and window size the prompts get.
func runDecodedKeys(ctx context.Context, in io.Reader, out io.Writer, timeout time.Duration, signals <-chan os.Signal) error {
	// Raw mode clears OPOST, so "\n" would not return the carriage. A pipe
	// or file on stdin is wrapped so EOF ends the program: bubbletea's read
	// loop ends quietly at EOF and the program keeps running. The quit is
	// delayed because bubbletea flushes input it buffered for escape-sequence
	// disambiguation after the read that hit EOF returns, so quitting at once
	// would drop the last keys. A terminal is left as is; it has no EOF in
	// raw mode, and bubbletea needs the file to enter it.
	var p *tea.Program
	eol := "\n"
	if _, ok := rawInputFile(in); ok {
		eol = "\r\n"
	} else {
		in = eofQuitReader{r: in, quit: func() { time.AfterFunc(eofQuitDelay, p.Quit) }}
	}
	p = cmdio.NewTeaProgram(&keysModel{out: out, eol: eol}, in, out, nil,
		append(cmdio.TeaContextOptions(ctx, out), tea.WithoutSignalHandler())...)
	// Bubbletea's own signal handler is disabled, so SIGTERM and SIGINT are
	// turned into a quit message (see sendQuit) to let Run return and restore
	// the terminal.
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		select {
		case <-signals:
			sendQuit(p)
		case <-stop:
		}
	}()
	if timeout > 0 {
		timer := time.AfterFunc(timeout, func() { sendQuit(p) })
		defer timer.Stop()
	}
	_, err := p.Run()
	return err
}

// sendQuit asks p to quit, even when Run has not started yet: p.Quit drops the
// request until then, so a signal pending at startup would be lost. Send waits
// for the event loop, and returns once Run ends without reaching it.
func sendQuit(p *tea.Program) {
	p.Send(tea.Quit())
}

// eofQuitReader calls quit when the wrapped reader reports EOF.
type eofQuitReader struct {
	r    io.Reader
	quit func()
}

func (e eofQuitReader) Read(p []byte) (int, error) {
	n, err := e.r.Read(p)
	if errors.Is(err, io.EOF) {
		e.quit()
	}
	return n, err
}
