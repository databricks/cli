package cmdiotest_test

import (
	"context"
	"runtime"
	"testing"
	"time"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/cmdio/cmdiotest"
	"github.com/databricks/cli/libs/termemu"
)

// slowTerminal answers every query, but only after the program has had
// time to quit, the way a terminal over a slow link does.
var slowTerminal = &cmdiotest.Responder{Delay: 300 * time.Millisecond}

// terminalAfterQuit answers only once the program has returned, so the replies are
// unread when it quits however long the test's own steps take. A program that
// waits for the replies before it returns cannot use it.
var terminalAfterQuit = &cmdiotest.Responder{AfterReturn: true}

func skipLeftoverOnWindows(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("on Windows bubbletea's input reader can outlive the program and take the leftover bytes first")
	}
}

// TestQueriesPin_PromptQuitBeforeReplies pins the terminal queries a prompt
// writes and the reply bytes left unread when it quits before a slow
// terminal answers. v1 writes no queries, so these goldens are empty
// sentinels the v2 swap fills in with the queries it adds and the replies
// the shell would read next.
func TestQueriesPin_PromptQuitBeforeReplies(t *testing.T) {
	t.Parallel()
	skipLeftoverOnWindows(t)
	tm := cmdiotest.StartOnPipetermWith(t, cmdiotest.Options{Responder: terminalAfterQuit, CaptureLeftover: true}, func(ctx context.Context) (string, error) {
		return cmdio.RunPrompt(ctx, cmdio.PromptOptions{Label: "Value"})
	})
	tm.WaitForScreen("Value")
	typeKeys(tm, "ab")
	tm.Type(termemu.KeyEnter)
	pinPromptResult(t, tm, "01-result")
	goldenQueries(t, tm, "02-queries")
	leftover, err := tm.Leftover()
	if err != nil {
		t.Fatal(err)
	}
	goldenText(t, "03-leftover", quoted(leftover))
}

// TestQueriesPin_PromptQuitBeforeRepliesTTY is TestQueriesPin_PromptQuitBeforeReplies
// with stdin posing as a terminal. NewTeaProgram installs the reply guard only
// on a terminal, so this is the path a user gets: the quit waits for the
// cursor report, and no reply is left for the shell.
func TestQueriesPin_PromptQuitBeforeRepliesTTY(t *testing.T) {
	t.Parallel()
	skipLeftoverOnWindows(t)
	tm := cmdiotest.StartOnPipetermWith(t, cmdiotest.Options{Responder: slowTerminal, CaptureLeftover: true, StdinTTY: true}, func(ctx context.Context) (string, error) {
		return cmdio.RunPrompt(ctx, cmdio.PromptOptions{Label: "Value"})
	})
	tm.WaitForScreen("Value")
	typeKeys(tm, "ab")
	tm.Type(termemu.KeyEnter)
	pinPromptResult(t, tm, "01-result")
	goldenQueries(t, tm, "02-queries")
	leftover, err := tm.Leftover()
	if err != nil {
		t.Fatal(err)
	}
	goldenText(t, "03-leftover", quoted(leftover))
}

// TestQueriesPin_SelectQuitBeforeReplies is the select counterpart of
// TestQueriesPin_PromptQuitBeforeReplies.
func TestQueriesPin_SelectQuitBeforeReplies(t *testing.T) {
	t.Parallel()
	skipLeftoverOnWindows(t)
	tm := cmdiotest.StartOnPipetermWith(t, cmdiotest.Options{Responder: terminalAfterQuit, CaptureLeftover: true}, func(ctx context.Context) (string, error) {
		return cmdio.SelectOrdered(ctx, pinItems(), "Pick one")
	})
	tm.WaitForScreen("gamma")
	tm.Type(termemu.KeyEnter)
	_, _ = tm.Result()
	goldenQueries(t, tm, "01-queries")
	leftover, err := tm.Leftover()
	if err != nil {
		t.Fatal(err)
	}
	goldenText(t, "02-leftover", quoted(leftover))
}

// TestQueriesPin_PromptTerminalAnswersAtOnce pins the queries and leftover
// when the terminal answers at once, before the user quits. As above, v1
// writes no queries, so the goldens are empty sentinels for the v2 swap.
func TestQueriesPin_PromptTerminalAnswersAtOnce(t *testing.T) {
	t.Parallel()
	skipLeftoverOnWindows(t)
	tm := cmdiotest.StartOnPipetermWith(t, cmdiotest.Options{Responder: &cmdiotest.Responder{}, CaptureLeftover: true}, func(ctx context.Context) (string, error) {
		return cmdio.RunPrompt(ctx, cmdio.PromptOptions{Label: "Value"})
	})
	tm.WaitForScreen("Value")
	// Replies are written on a poll, so without this they could land between
	// the typed keys. The golden is the same either way, but the wait keeps
	// the reply and the key from racing.
	tm.WaitForReplies()
	typeKeys(tm, "ab")
	tm.Golden("01-typed")
	tm.Type(termemu.KeyEnter)
	pinPromptResult(t, tm, "02-result")
	goldenQueries(t, tm, "03-queries")
	leftover, err := tm.Leftover()
	if err != nil {
		t.Fatal(err)
	}
	goldenText(t, "04-leftover", quoted(leftover))
}

// TestQueriesPin_PromptUnsolicitedBackgroundReply pins what a prompt does
// with an OSC 11 (background color) reply that arrives on its input without
// it having asked, e.g. a late answer to a query written before the prompt
// started.
func TestQueriesPin_PromptUnsolicitedBackgroundReply(t *testing.T) {
	t.Parallel()
	tm := newPinPrompt(t)
	typeKeys(tm, "ab", "\x1b]11;rgb:0000/0000/0000\x1b\\")
	tm.Golden("01-after-reply")
	tm.Type(termemu.KeyEnter)
	pinPromptResult(t, tm, "02-result")
}
