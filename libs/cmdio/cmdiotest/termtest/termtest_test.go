package termtest

import (
	"context"
	"io"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A reply the responder still owes must not hold WaitForExit: the program has
// returned, and the reply is only written to input nobody reads.
func TestWaitForExit_NotHeldByPendingReply(t *testing.T) {
	tm := RunWith(t, Options{Responder: &Responder{Delay: 200 * time.Millisecond}, CaptureLeftover: true}, func(ctx context.Context) (struct{}, error) {
		_, out := Streams(ctx)
		_, err := io.WriteString(out, "\x1b[6n")
		return struct{}{}, err
	})
	assert.True(t, tm.WaitForExit(50*time.Millisecond))
}

// A program that writes OSC 11 and returns without reading leaves the reply
// unread, so the shell reads it next.
func TestLeftover_AnswersOSC11(t *testing.T) {
	tm := RunWith(t, Options{Responder: &Responder{}, CaptureLeftover: true}, func(ctx context.Context) (struct{}, error) {
		_, out := Streams(ctx)
		_, err := io.WriteString(out, "\x1b]11;?\x1b\\")
		return struct{}{}, err
	})
	leftover, err := tm.Leftover()
	require.NoError(t, err)
	assert.Equal(t, DefaultReply("OSC 11"), string(leftover))
}
