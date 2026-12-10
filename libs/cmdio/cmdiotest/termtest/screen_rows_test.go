package termtest

import (
	"testing"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/termemu"
	"github.com/stretchr/testify/assert"
)

func TestScreenRows_NonPositiveUsesDefault(t *testing.T) {
	assert.Equal(t, cmdio.TestTerminalHeight, screenRows(0))
	assert.Equal(t, cmdio.TestTerminalHeight, screenRows(-1))
	assert.Equal(t, 200, screenRows(200))
}

func TestScreenRows_NegativeDoesNotPanic(t *testing.T) {
	assert.NotPanics(t, func() {
		s := termemu.NewScreen(cmdio.TestTerminalWidth, screenRows(-5))
		_ = s.Close()
	})
}
