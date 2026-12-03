package cmdio

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"
)

// readLine reads a line from the reader and returns it without the trailing newline characters.
// It is unbuffered because cmdio's stdin is also unbuffered.
// If we were to add a [bufio.Reader] to the mix, we would need to update the other uses of the reader.
// Once cmdio's stdio is made to be buffered, this function can be removed.
func readLine(r io.Reader) (string, error) {
	var b strings.Builder
	buf := make([]byte, 1)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			if buf[0] == '\n' {
				break
			}
			if buf[0] != '\r' {
				b.WriteByte(buf[0])
			}
		}
		if err != nil {
			if b.Len() == 0 {
				return "", err
			}
			break
		}
	}
	return b.String(), nil
}

// Ask prompts the user with a question and returns the entered answer.
// If the user just presses enter, defaultVal is returned.
func Ask(ctx context.Context, question, defaultVal string) (string, error) {
	ans, _, err := ask(ctx, question, defaultVal, false)
	return ans, err
}

// ask is Ask, and also returns how long after the question was printed the
// answer was read: the time from the return of the question's write to the
// end of the answer's line. With discardTypedAhead it discards what was typed
// at the stdin terminal (see DiscardInput) after it printed the question and
// before it reads the answer.
func ask(ctx context.Context, question, defaultVal string, discardTypedAhead bool) (string, time.Duration, error) {
	c := fromContext(ctx)

	// Add default value to question prompt.
	if defaultVal != "" {
		question += fmt.Sprintf(` [%s]`, defaultVal)
	}
	question += `: `

	// Print prompt.
	_, err := io.WriteString(c.err, question)
	if err != nil {
		return "", 0, err
	}
	shown := time.Now()

	if discardTypedAhead {
		if err := DiscardInput(ctx); err != nil {
			return "", 0, err
		}
	}

	// Read user input. Trim new line characters.
	ans, err := readLine(c.in)
	if err != nil {
		return "", 0, err
	}
	after := time.Since(shown)

	// Return default value if user just presses enter.
	if ans == "" {
		return defaultVal, after, nil
	}

	return ans, after, nil
}

// AskCancellable is like Ask, but stops waiting for the answer when ctx is
// done and returns ctx.Err(). Reading the input cannot be interrupted, so the
// read keeps running in the background and its result is discarded. The
// caller must not read the input again after a cancelled call, because the
// abandoned read would consume the next line.
func AskCancellable(ctx context.Context, question, defaultVal string) (string, error) {
	ans, _, err := askCancellable(ctx, question, defaultVal, false)
	return ans, err
}

// AskCancellableAfterQuestion is like AskCancellable, but reads only what is
// typed after the question was printed: it discards what was typed at the
// stdin terminal before (see DiscardInput) right before it reads, also a line
// not ended by Enter yet, so a key pressed while the CLI was busy cannot
// answer the question. Where that input cannot be discarded, it returns the
// error without reading.
//
// It also returns how long after the question was printed the answer was
// read, for input that cannot be discarded, such as that of a platform
// without the flush. The time starts when the question's write returns, not
// when the call starts, so a slow write does not count: a line that was typed
// before the question was printed is read at once, however long the write
// took.
func AskCancellableAfterQuestion(ctx context.Context, question, defaultVal string) (string, time.Duration, error) {
	return askCancellable(ctx, question, defaultVal, true)
}

// askCancellable is AskCancellableAfterQuestion; discardTypedAhead is that of
// ask.
func askCancellable(ctx context.Context, question, defaultVal string, discardTypedAhead bool) (string, time.Duration, error) {
	type answer struct {
		ans   string
		after time.Duration
		err   error
	}
	answers := make(chan answer, 1)
	go func() {
		ans, after, err := ask(ctx, question, defaultVal, discardTypedAhead)
		answers <- answer{ans, after, err}
	}()

	select {
	case <-ctx.Done():
		return "", 0, ctx.Err()
	case a := <-answers:
		return a.ans, a.after, a.err
	}
}

// AskYesOrNo prompts the user with a question and returns true if the answer
// is "y" or "yes" (case-insensitive). Any other answer, including an empty
// one, returns false.
func AskYesOrNo(ctx context.Context, question string) (bool, error) {
	ans, err := Ask(ctx, question+" [y/N]", "")
	return isYes(ans), err
}

// AskYesOrNoCancellable is AskYesOrNo through AskCancellable: it stops waiting
// and returns ctx.Err() when ctx is done.
func AskYesOrNoCancellable(ctx context.Context, question string) (bool, error) {
	ans, err := AskCancellable(ctx, question+" [y/N]", "")
	return isYes(ans), err
}

func isYes(ans string) bool {
	ans = strings.ToLower(strings.TrimSpace(ans))
	return ans == "y" || ans == "yes"
}
