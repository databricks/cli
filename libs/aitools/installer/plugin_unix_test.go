//go:build unix

package installer

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// expiringContext is a context whose deadline the test expires by hand, by
// closing done.
type expiringContext struct {
	context.Context
	done chan struct{}
}

func (c *expiringContext) Done() <-chan struct{} { return c.done }

func (c *expiringContext) Err() error {
	select {
	case <-c.done:
		return context.DeadlineExceeded
	default:
		return nil
	}
}

func TestRunAgentCmdTimeoutStopsDescendants(t *testing.T) {
	// The agent CLI leaves a child holding its output pipes. Killing only the
	// CLI would leave the command waiting for the child to exit.
	//
	// The deadline expires only once the shell has started its child. A group
	// signal sent while the shell is still forking can miss the new child on
	// macOS, which then holds the pipes for the whole grace period.
	ready := filepath.Join(t.TempDir(), "ready")
	ctx := &expiringContext{Context: t.Context(), done: make(chan struct{})}
	var expire sync.Once
	expireDeadline := func() { expire.Do(func() { close(ctx.done) }) }
	// Stop the command and its children if the test fails before the deadline.
	t.Cleanup(expireDeadline)
	// $1 is the ready file. wait is a builtin: the shell forks nothing after
	// writing it.
	argv := []string{"sh", "-c", `sleep 30 & echo $! > "$1"; wait`, "sh", ready}

	errCh := make(chan error, 1)
	go func() {
		_, err := runAgentCmd(ctx, time.Minute, argv)
		errCh <- err
	}()
	require.Eventually(t, func() bool {
		b, err := os.ReadFile(ready)
		return err == nil && strings.TrimSpace(string(b)) != ""
	}, 10*time.Second, 10*time.Millisecond, "the shell never started its child")

	start := time.Now()
	expireDeadline()
	err := <-errCh
	require.Error(t, err)
	assert.Less(t, time.Since(start), 5*time.Second)
	_, timedOut := errors.AsType[*agentCmdTimeoutError](err)
	assert.True(t, timedOut)
}

func TestRunAgentCmdTimeoutFires(t *testing.T) {
	// runAgentCmd applies its own timeout. sleep forks nothing, so the group
	// signal cannot race a fork.
	start := time.Now()
	_, err := runAgentCmd(t.Context(), 100*time.Millisecond, []string{"sleep", "30"})
	require.Error(t, err)
	assert.Less(t, time.Since(start), 5*time.Second)
	_, timedOut := errors.AsType[*agentCmdTimeoutError](err)
	assert.True(t, timedOut)
}
