package tui

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

// keysExitCtrlC is the number of Ctrl+C presses that end the keys program.
// A single press is recorded like any other key so it can be inspected.
const keysExitCtrlC = 2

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
	key, ok := msg.(tea.KeyMsg)
	if !ok {
		return m, nil
	}
	line := fmt.Sprintf("key=%q type=%d runes=%q alt=%t paste=%t",
		key.String(), key.Type, string(key.Runes), key.Alt, key.Paste)
	fmt.Fprint(m.out, line+m.eol)
	if key.Type == tea.KeyCtrlC {
		m.ctrlC++
		if m.ctrlC >= keysExitCtrlC {
			return m, tea.Quit
		}
	}
	return m, nil
}

func (m *keysModel) View() string { return "" }

func newKeysCmd() *cobra.Command {
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:   "keys",
		Short: "Print each key message bubbletea decodes from stdin",
		Long: `Print one line per key message that bubbletea decodes from stdin.

Uses the same tea.Program options as cmdio's prompts, so the output shows how
this terminal encodes Esc, Alt+x, Shift+Enter, Ctrl+H vs Backspace, AltGr and
bracketed paste. Exits on two Ctrl+C presses, when stdin ends, or after --timeout.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			in := cmd.InOrStdin()
			out := cmd.ErrOrStderr()
			// SIGTERM and SIGINT take the normal return path so the terminal is
			// restored. Typed Ctrl+C is not a signal here: raw mode clears ISIG.
			signals := make(chan os.Signal, 1)
			signal.Notify(signals, syscall.SIGTERM, syscall.SIGINT)
			defer signal.Stop(signals)
			return runDecodedKeys(in, out, timeout, signals)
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

// runDecodedKeys runs the bubbletea program. Its options mirror cmdio's
// runTUI, which does not expose a way to run a custom model, so keep them in
// sync with libs/cmdio/io.go.
func runDecodedKeys(in io.Reader, out io.Writer, timeout time.Duration, signals <-chan os.Signal) error {
	// Raw mode clears OPOST, so "\n" would not return the carriage. A pipe
	// or file on stdin is wrapped so EOF ends the program: bubbletea v1 drops
	// io.EOF from its read loop and keeps running. A terminal is left as is;
	// it has no EOF in raw mode, and bubbletea needs the file to enter it.
	var p *tea.Program
	eol := "\n"
	if _, ok := rawInputFile(in); ok {
		eol = "\r\n"
	} else {
		in = eofQuitReader{r: in, quit: func() { p.Quit() }}
	}
	p = tea.NewProgram(&keysModel{out: out, eol: eol},
		tea.WithInput(in),
		tea.WithOutput(out),
		tea.WithoutSignalHandler(),
	)
	// Bubbletea's own signal handler is disabled, so forward the signals to Quit
	// to let Run return and restore the terminal.
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		select {
		case <-signals:
			p.Quit()
		case <-stop:
		}
	}()
	if timeout > 0 {
		timer := time.AfterFunc(timeout, p.Quit)
		defer timer.Stop()
	}
	_, err := p.Run()
	return err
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
