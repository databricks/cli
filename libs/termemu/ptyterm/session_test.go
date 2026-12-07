package ptyterm_test

import (
	"testing"

	"github.com/charmbracelet/x/xpty"
	"github.com/stretchr/testify/assert"

	"github.com/databricks/cli/libs/termemu/ptyterm"
)

// ptyterm's own sentinel keeps xpty out of the API, yet callers can still match
// xpty's error with errors.Is.
func TestErrUnsupportedWrapsXptySentinel(t *testing.T) {
	assert.ErrorIs(t, ptyterm.ErrUnsupported, xpty.ErrUnsupported)
	assert.NotEqual(t, xpty.ErrUnsupported, ptyterm.ErrUnsupported)
}
