//go:build unix

package zerobus

import (
	"context"
	"errors"
	"fmt"
	"syscall"
	"testing"

	"github.com/databricks/cli/libs/process"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWriteBatchesSignalExitCode(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP} {
		t.Run(sig.String(), func(t *testing.T) {
			ctx, cancel := context.WithCancelCause(t.Context())
			defer cancel(nil)
			attempts := newTestTracker(true)
			writer := &failingWriter{
				attempts: attempts,
				failAt:   -1,
				cancelAt: 0,
				cancel:   func() { cancel(&process.InterruptError{Signal: sig}) },
			}
			var lines []string
			written, _, err := writeBatches(ctx, writer, attempts, testEndpoint, [][][]byte{{[]byte(`{}`)}, {[]byte(`{}`)}, {[]byte(`{}`)}}, func(line string) {
				lines = append(lines, line)
			})
			require.Equal(t, 1, written)
			exitErr, ok := errors.AsType[*ExitError](err)
			require.True(t, ok, "%v", err)
			want := 128 + int(sig)
			assert.Equal(t, want, exitErr.Code)
			batchErr, ok := errors.AsType[*BatchesError](err)
			require.True(t, ok)
			require.Len(t, batchErr.Failures, 1)
			assert.Equal(t, want, batchErr.Failures[0].Code)
			require.Len(t, lines, 1)
			assert.Contains(t, lines[0], fmt.Sprintf("failed (exit %d)", want))
			assert.Contains(t, err.Error(), fmt.Sprintf("batch 2 (%d)", want))
		})
	}
}

func TestSingleBatchSignalExitCode(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP} {
		t.Run(sig.String(), func(t *testing.T) {
			ctx, cancel := context.WithCancelCause(t.Context())
			cancel(&process.InterruptError{Signal: sig})
			attempts := newTestTracker(true)
			writer := &failingWriter{attempts: attempts, failAt: 0, err: context.Canceled, cancelAt: -1}
			_, _, err := writeBatches(ctx, writer, attempts, testEndpoint, [][][]byte{{[]byte(`{}`)}}, func(string) {})
			exitErr, ok := errors.AsType[*ExitError](err)
			require.True(t, ok, "%v", err)
			assert.Equal(t, 128+int(sig), exitErr.Code)
			assert.ErrorIs(t, err, context.Canceled)
		})
	}
}
