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
	"github.com/muesli/cancelreader"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

// keysExitCtrlC is the number of Ctrl+C presses that end the keys program.
// A single press is recorded like any other key so it can be inspected.
const keysExitCtrlC = 2

// readerExitWait bounds the wait for the raw reader goroutine after Cancel.
const readerExitWait = 500 * time.Millisecond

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
	var (
		raw     bool
		timeout time.Duration
	)
	cmd := &cobra.Command{
		Use:   "keys",
		Short: "Print each key message bubbletea decodes from stdin",
		Long: `Print one line per key message that bubbletea decodes from stdin.

Uses the same tea.Program options as cmdio's prompts, so the output shows how
this terminal encodes Esc, Alt+x, Shift+Enter, Ctrl+H vs Backspace, AltGr and
bracketed paste. Exits on two Ctrl+C presses, when stdin ends, or after --timeout.

With --raw, bubbletea is bypassed: when stdin is a terminal it is put in raw
mode, and each chunk of bytes read is printed as hex and quoted text.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			in := cmd.InOrStdin()
			out := cmd.ErrOrStderr()
			// SIGTERM and SIGINT take the normal return path so the terminal is
			// restored. Typed Ctrl+C is not a signal here: raw mode clears ISIG.
			signals := make(chan os.Signal, 1)
			signal.Notify(signals, syscall.SIGTERM, syscall.SIGINT)
			defer signal.Stop(signals)
			if raw {
				return runRawKeys(in, out, timeout, signals)
			}
			return runDecodedKeys(in, out, timeout, signals)
		},
	}
	cmd.Flags().BoolVar(&raw, "raw", false, "bypass bubbletea and print the raw bytes read from stdin")
	cmd.Flags().DurationVar(&timeout, "timeout", 0, "exit after this duration (0 waits for Ctrl+C)")
	cmd.PreRunE = func(cmd *cobra.Command, args []string) error {
		if timeout < 0 {
			return fmt.Errorf("--timeout must not be negative, got %s", timeout)
		}
		return nil
	}
	return cmd
}

// rawInputFile returns stdin as a file when it is a terminal. bubbletea and the
// --raw path put that file in raw mode, which is why output needs "\r\n". An
// MSYS2 pty pipe counts as a terminal for cmdio but can't be put in raw mode,
// so this asks the file itself.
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

// runRawKeys reads stdin in raw mode without bubbletea. It returns on EOF, on
// timeout, after two Ctrl+C bytes, or when a signal arrives on signals.
func runRawKeys(in io.Reader, out io.Writer, timeout time.Duration, signals <-chan os.Signal) error {
	// Raw mode clears OPOST, so "\n" would not return the carriage. Print
	// "\r\n" in that case so each line starts at column 0.
	eol := "\n"
	// A terminal's read is made cancelable, so the reader goroutine is stopped
	// before the terminal is restored and cannot take what is typed into the
	// shell afterwards. Other inputs are read directly: cancelreader refuses a
	// regular file on Linux and, on Windows, reads the console in place of a
	// redirected stdin. Their goroutine ends with the process.
	r := in
	var cancel func() bool
	closeReader := func() {}
	if f, ok := rawInputFile(in); ok {
		state, err := term.MakeRaw(int(f.Fd()))
		if err != nil {
			return err
		}
		defer func() { _ = term.Restore(int(f.Fd()), state) }()
		eol = "\r\n"
		cr, err := cancelreader.NewReader(f)
		if err != nil {
			return err
		}
		r, cancel, closeReader = cr, cr.Cancel, func() { _ = cr.Close() }
	}

	chunks := make(chan []byte)
	readErr := make(chan error, 1)
	stop := make(chan struct{})
	exited := make(chan struct{})
	// Registered after the restore above, so it runs first: the reader is stopped
	// before the terminal is restored.
	defer func() {
		close(stop)
		// Cancel reports whether a blocked Read can be interrupted. Where it
		// cannot (cancelreader's fallback reader, which wraps anything other
		// than stdin on Windows) the goroutine may stay blocked in Read, so
		// waiting for it would hang the command. The wait is bounded for the
		// same reason, as bubbletea bounds its own.
		if cancel != nil && cancel() {
			select {
			case <-exited:
			case <-time.After(readerExitWait):
			}
		}
		closeReader()
	}()
	go func() {
		defer close(exited)
		buf := make([]byte, 256)
		for {
			n, err := r.Read(buf)
			if n > 0 {
				chunk := make([]byte, n)
				copy(chunk, buf[:n])
				select {
				case chunks <- chunk:
				case <-stop:
					return
				}
			}
			if err != nil {
				readErr <- err
				return
			}
		}
	}()

	var timeoutC <-chan time.Time
	if timeout > 0 {
		timer := time.NewTimer(timeout)
		defer timer.Stop()
		timeoutC = timer.C
	}

	ctrlC := 0
	for {
		select {
		case chunk := <-chunks:
			fmt.Fprintf(out, "raw bytes=% x text=%q%s", chunk, string(chunk), eol)
			for _, b := range chunk {
				if b == 0x03 {
					ctrlC++
				}
			}
			if ctrlC >= keysExitCtrlC {
				return nil
			}
		case err := <-readErr:
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		case <-timeoutC:
			return nil
		case <-signals:
			return nil
		}
	}
}
