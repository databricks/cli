package process

import (
	"context"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNotifyInterruptWithoutSignal(t *testing.T) {
	ctx, stop := NotifyInterrupt(t.Context(), os.Interrupt)
	assert.NoError(t, ctx.Err())
	assert.Nil(t, stop())
	assert.ErrorIs(t, ctx.Err(), context.Canceled)
}
