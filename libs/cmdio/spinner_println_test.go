package cmdio_test

import (
	"context"
	"strings"
	"sync"
	"testing"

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
	// A failed wait must not leave the command blocked on these.
	closeDrawn := sync.OnceFunc(func() { close(drawn) })
	closeRelease := sync.OnceFunc(func() { close(release) })
	t.Cleanup(closeDrawn)
	t.Cleanup(closeRelease)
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
