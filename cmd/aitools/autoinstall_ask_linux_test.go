package aitools

import (
	"io"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/databricks/cli/libs/aitools/autoinstall"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

// openPseudoTerminal returns the two ends of a new pseudo-terminal: what is
// written to the controller is typed at the terminal.
func openPseudoTerminal(t *testing.T) (controller, terminal *os.File) {
	controller, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("no pseudo-terminal: %v", err)
	}
	t.Cleanup(func() { _ = controller.Close() })
	require.NoError(t, unix.IoctlSetPointerInt(int(controller.Fd()), unix.TIOCSPTLCK, 0))
	n, err := unix.IoctlGetInt(int(controller.Fd()), unix.TIOCGPTN)
	require.NoError(t, err)
	terminal, err = os.OpenFile("/dev/pts/"+strconv.Itoa(n), os.O_RDWR|unix.O_NOCTTY, 0)
	require.NoError(t, err)
	t.Cleanup(func() { _ = terminal.Close() })
	return controller, terminal
}

// waitForEcho waits until the terminal echoed s, which it does once it took
// what was typed, also a line not ended by Enter yet.
func waitForEcho(t *testing.T, controller *os.File, s string) {
	require.NoError(t, controller.SetReadDeadline(time.Now().Add(5*time.Second)))
	var echoed []byte
	buf := make([]byte, 64)
	for !strings.Contains(string(echoed), s) {
		n, err := controller.Read(buf)
		require.NoError(t, err, "the terminal did not echo %q", s)
		echoed = append(echoed, buf[:n]...)
	}
}

// pendingInput returns the number of bytes typed at the terminal and not read
// yet.
func pendingInput(t *testing.T, terminal *os.File) int {
	n, err := unix.IoctlGetInt(int(terminal.Fd()), unix.TIOCINQ)
	require.NoError(t, err)
	return n
}

// A "y" typed while the login ran, before the question was shown, does not
// agree: the terminal input is flushed once the question is shown, and only
// the answer typed after the question counts.
func TestAskAtLoginIgnoresAYesTypedBeforeTheQuestion(t *testing.T) {
	setupAutoInstallHome(t, unaskedState)
	t.Cleanup(autoinstall.ResetDeclined)
	// The window of the CLI, which setupAutoInstallHome turns off.
	typedAheadWindow = 300 * time.Millisecond
	controller, terminal := openPseudoTerminal(t)
	var stderr lockedBuffer
	ctx := cmdio.InContext(t.Context(), cmdio.NewIO(t.Context(), flags.OutputText, terminal, cmdio.FakeTTY(io.Discard), cmdio.FakeTTY(&stderr), "", ""))

	_, err := controller.WriteString("y\n")
	require.NoError(t, err)
	require.Eventually(t, func() bool { return pendingInput(t, terminal) > 0 }, 5*time.Second, time.Millisecond)

	answers := make(chan loginAnswer, 1)
	go func() { answers <- askConsent(ctx, []string{"Cursor"}, "test") }()

	// The "y" is flushed once the question is shown.
	require.Eventually(t, func() bool { return strings.Contains(stderr.String(), cursorQuestion) }, 5*time.Second, time.Millisecond,
		"the question was not asked")
	require.Eventually(t, func() bool { return pendingInput(t, terminal) == 0 }, 5*time.Second, time.Millisecond)
	// The user reads the question, then declines.
	time.Sleep(2 * typedAheadWindow)
	_, err = controller.WriteString("n\n")
	require.NoError(t, err)

	var got loginAnswer
	select {
	case got = <-answers:
	case <-time.After(10 * time.Second):
		t.Fatal("the question was not answered")
	}
	require.True(t, got.asked)
	assert.Equal(t, autoinstall.ConsentOptedOut, got.answer)
	assert.True(t, got.stored)
	assert.Equal(t, cursorQuestion+"  Skipped. You won't be asked again; to install Databricks AI tools later, run: databricks aitools install\n", stderr.String())
	s, err := autoinstall.Load(ctx)
	require.NoError(t, err)
	assert.Equal(t, autoinstall.State{OptedOut: true, ConsentAsked: true, ID: "treatment-machine"}, s)
}

// A "y" typed while the login ran but not ended by Enter does not agree when
// the user presses Enter at the question: it is discarded with the rest of
// what was typed before the question, so that Enter gives an empty reply and
// the question is asked again.
func TestAskAtLoginIgnoresAYesTypedWithoutEnterBeforeTheQuestion(t *testing.T) {
	setupAutoInstallHome(t, unaskedState)
	t.Cleanup(autoinstall.ResetDeclined)
	// The window of the CLI, which setupAutoInstallHome turns off.
	typedAheadWindow = 300 * time.Millisecond
	controller, terminal := openPseudoTerminal(t)
	var stderr lockedBuffer
	ctx := cmdio.InContext(t.Context(), cmdio.NewIO(t.Context(), flags.OutputText, terminal, cmdio.FakeTTY(io.Discard), cmdio.FakeTTY(&stderr), "", ""))

	_, err := controller.WriteString("y")
	require.NoError(t, err)
	waitForEcho(t, controller, "y")

	answers := make(chan loginAnswer, 1)
	go func() { answers <- askConsent(ctx, []string{"Cursor"}, "test") }()

	require.Eventually(t, func() bool { return strings.Count(stderr.String(), cursorQuestion) == 1 }, 5*time.Second, time.Millisecond,
		"the question was not asked")
	// The user reads the question and presses Enter.
	time.Sleep(2 * typedAheadWindow)
	_, err = controller.WriteString("\n")
	require.NoError(t, err)
	// Only the line that takes the answer is asked again, below the card.
	require.Eventually(t, func() bool { return strings.Count(stderr.String(), installQuestion) == 2 }, 5*time.Second, time.Millisecond,
		"the question was not asked again")
	// Then declines.
	time.Sleep(2 * typedAheadWindow)
	_, err = controller.WriteString("n\n")
	require.NoError(t, err)

	var got loginAnswer
	select {
	case got = <-answers:
	case <-time.After(10 * time.Second):
		t.Fatal("the question was not answered")
	}
	require.True(t, got.asked)
	assert.Equal(t, autoinstall.ConsentOptedOut, got.answer)
	assert.True(t, got.stored)
	assert.Equal(t, cursorQuestion+installQuestion+"  Skipped. You won't be asked again; to install Databricks AI tools later, run: databricks aitools install\n", stderr.String())
	s, err := autoinstall.Load(ctx)
	require.NoError(t, err)
	assert.Equal(t, autoinstall.State{OptedOut: true, ConsentAsked: true, ID: "treatment-machine"}, s)
}
