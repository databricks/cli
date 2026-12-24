package cmdio_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/cmdio/cmdiotest"
	"github.com/stretchr/testify/assert"
)

// A line printed while the spinner runs gets a line of its own above the
// spinner, and the spinner keeps drawing below it. Written to stderr directly,
// the line would start where the spinner left the cursor, after its text.
func TestSpinnerPrintlnPrintsAboveTheSpinner(t *testing.T) {
	drawn := make(chan struct{})
	release := make(chan struct{})
	closeDrawn := sync.OnceFunc(func() { close(drawn) })
	closeRelease := sync.OnceFunc(func() { close(release) })
	prog := cmdiotest.StartOnPipeterm(t, func(ctx context.Context) (struct{}, error) {
		sp := cmdio.NewSpinner(ctx)
		defer sp.Close()
		sp.Update("Waiting for the first frame")
		<-drawn
		sp.Println("A line from the command")
		sp.Update("Waiting after the line")
		<-release
		return struct{}{}, nil
	})
	// Registered after the program, so they run first: a failed wait must not
	// leave the command blocked on these while the program's cleanup waits.
	t.Cleanup(closeDrawn)
	t.Cleanup(closeRelease)
	prog.WaitForScreen("Waiting for the first frame")
	closeDrawn()
	snap := prog.WaitForScreen("Waiting after the line")
	closeRelease()

	lines := strings.Split(snap.Text(), "\n")
	assert.Contains(t, lines, "A line from the command", "screen:\n%s", snap.Text())
	assert.Regexp(t, `(?m)^\S Waiting after the line$`, snap.Text())
	_, _ = prog.Result()
}

// Without a running spinner the line goes to stderr as LogString writes it.
func TestSpinnerPrintlnAfterClose(t *testing.T) {
	prog := cmdiotest.StartOnPipeterm(t, func(ctx context.Context) (struct{}, error) {
		sp := cmdio.NewSpinner(ctx)
		sp.Update("Waiting")
		sp.Close()
		sp.Println("A line after the spinner")
		return struct{}{}, nil
	})
	prog.WaitForScreen("A line after the spinner")
	_, _ = prog.Result()
}

// A line printed while Close runs is not lost: it is either printed by the
// program before it quits or written once the program has ended. A line that
// reached the program after its quit would be dropped, and one written to stderr
// while the program is still drawing could be erased by its last frame.
func TestSpinnerPrintlnDuringClose(t *testing.T) {
	const runs = 20
	drawn := make(chan struct{})
	prog := cmdiotest.StartOnPipetermWith(t, cmdiotest.Options{ScreenRows: 2 * runs}, func(ctx context.Context) (struct{}, error) {
		for i := range runs {
			sp := cmdio.NewSpinner(ctx)
			sp.Update(fmt.Sprintf("Waiting %d", i))
			<-drawn
			closed := make(chan struct{})
			go func() {
				sp.Close()
				close(closed)
			}()
			// Staggered so some lines land between the quit and the end of the program.
			time.Sleep(time.Duration(i) * 10 * time.Microsecond)
			sp.Println(fmt.Sprintf("Line %d", i))
			<-closed
		}
		return struct{}{}, nil
	})
	// Registered after the program, so it runs first: a failed wait must not
	// leave the command blocked on drawn while the program's cleanup waits.
	t.Cleanup(func() { close(drawn) })
	for i := range runs {
		prog.WaitForScreen(fmt.Sprintf("Waiting %d", i))
		drawn <- struct{}{}
	}
	_, _ = prog.Result()
	text := prog.Snapshot().Text()
	lines := strings.Split(text, "\n")
	for i := range runs {
		assert.Contains(t, lines, fmt.Sprintf("Line %d", i), "screen:\n%s", text)
	}
}

// A line printed right after the context is canceled, while the Close that the
// cancel starts runs, is not lost: the program prints it before it quits, or it
// is written once the program has ended.
func TestSpinnerPrintlnAfterCancel(t *testing.T) {
	prog := cmdiotest.StartOnPipeterm(t, func(ctx context.Context) (struct{}, error) {
		ctx, cancel := context.WithCancel(ctx)
		sp := cmdio.NewSpinner(ctx)
		// As a command defers it: the line is out once Close returns.
		defer sp.Close()
		sp.Update("Waiting")
		cancel()
		sp.Println("A line after the cancel")
		return struct{}{}, nil
	})
	prog.WaitForScreen("A line after the cancel")
	_, _ = prog.Result()
}

// An empty line is printed as an empty line above the spinner, as LogString
// writes it, and lines taller than the screen scroll off the top while the
// spinner's text is drawn in full below them.
func TestSpinnerPrintlnEmptyAndTallLines(t *testing.T) {
	const rows = 5
	tall := make([]string, 2*rows)
	for i := range tall {
		tall[i] = fmt.Sprintf("Tall %d", i)
	}
	drawn := make(chan struct{})
	prog := cmdiotest.StartOnPipetermWith(t, cmdiotest.Options{ScreenRows: rows}, func(ctx context.Context) (struct{}, error) {
		sp := cmdio.NewSpinner(ctx)
		defer sp.Close()
		sp.Update("Waiting for the first frame")
		<-drawn
		sp.Println("Before")
		sp.Println("")
		sp.Println("After")
		sp.Update("Waiting after the short lines")
		<-drawn
		sp.Println(strings.Join(tall, "\n"))
		sp.Update("Waiting after the tall line")
		<-drawn
		return struct{}{}, nil
	})
	t.Cleanup(func() { close(drawn) })
	prog.WaitForScreen("Waiting for the first frame")
	drawn <- struct{}{}
	snap := prog.WaitForScreen("Waiting after the short lines")
	assert.Regexp(t, `(?m)^Before\n\nAfter\n\S Waiting after the short lines$`, snap.Text())
	drawn <- struct{}{}
	snap = prog.WaitForScreen("Waiting after the tall line")
	assert.Regexp(t, `(?m)^Tall 9\n\S Waiting after the tall line$`, snap.Text())
	drawn <- struct{}{}
	_, _ = prog.Result()
}

// Lines whose rows the program would count short leave no spinner text behind:
// tabs, which it counts as no columns, a wide character that does not fit at
// the end of a row, and a line that wraps to more rows than the screen has.
func TestSpinnerPrintlnWrappedLines(t *testing.T) {
	// The screen is as big as the program is told it is.
	width, rows := cmdio.TestTerminalWidth, cmdio.TestTerminalHeight
	lines := map[string]string{
		"tabs": strings.Repeat("tab\t", width/8+2),
		// The terminal moves 字 to the second row and the last w to a third;
		// counted by width, the line takes two.
		"wide":   strings.Repeat("w", width-1) + "字" + strings.Repeat("w", width-1),
		"screen": strings.Repeat("s", width*(rows+1)),
	}
	for name, line := range lines {
		t.Run(name, func(t *testing.T) {
			drawn := make(chan struct{})
			prog := cmdiotest.StartOnPipeterm(t, func(ctx context.Context) (struct{}, error) {
				sp := cmdio.NewSpinner(ctx)
				defer sp.Close()
				sp.Update("Waiting for the first frame")
				<-drawn
				sp.Println(line)
				sp.Update("Waiting after the line")
				<-drawn
				return struct{}{}, nil
			})
			t.Cleanup(func() { close(drawn) })
			prog.WaitForScreen("Waiting for the first frame")
			drawn <- struct{}{}
			snap := prog.WaitForScreen("Waiting after the line")
			assert.Regexp(t, `(?m)^\S Waiting after the line$`, snap.Text())
			drawn <- struct{}{}
			_, _ = prog.Result()
			assert.NotContains(t, prog.Snapshot().Text(), "Waiting", "screen after Close:\n%s", prog.Snapshot().Text())
		})
	}
}
