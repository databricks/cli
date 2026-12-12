package dresources

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// slowWait completes at once without a deadline and otherwise outlasts it, standing in for a
// wait longer than the max wait.
func slowWait(ctx context.Context) (struct{}, error) {
	if _, ok := ctx.Deadline(); !ok {
		return struct{}{}, nil
	}
	<-ctx.Done()
	return struct{}{}, ctx.Err()
}

func TestWaitAfterCreateRecordsWhetherItWaited(t *testing.T) {
	tests := []struct {
		name        string
		maxWait     time.Duration
		wantSkipped bool
	}{
		{
			name:    "no max wait",
			maxWait: MaxWaitUnset,
		},
		{
			name:        "max wait skips the wait",
			maxWait:     0,
			wantSkipped: true,
		},
		{
			name:        "max wait cuts the wait short",
			maxWait:     time.Millisecond,
			wantSkipped: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			saver := NewStateSaver(func(context.Context, string, any) error { return nil })
			ctx := WithResourceMaxWait(t.Context(), tc.maxWait)

			_, err := waitAfterCreate(ctx, saver, "new-id", &struct{}{}, slowWait)
			require.NoError(t, err)
			assert.Equal(t, tc.wantSkipped, saver.CreateWaitSkipped())
		})
	}
}
