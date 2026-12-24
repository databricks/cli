package cmdio

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestExpandTabsFromCol(t *testing.T) {
	assert.Equal(t, "no tabs", expandTabsFromCol("no tabs", 0))
	assert.Equal(t, "        x", expandTabsFromCol("\tx", 0))
	assert.Equal(t, "abcdefgh        x", expandTabsFromCol("abcdefgh\tx", 0))
	// A wide character takes two columns, an escape sequence none.
	assert.Equal(t, "字      x", expandTabsFromCol("字\tx", 0))
	assert.Equal(t, "\x1b[1mab\x1b[m      x", expandTabsFromCol("\x1b[1mab\x1b[m\tx", 0))
	// From a start column, as after a prompt.
	assert.Equal(t, "ab      x", expandTabsFromCol("ab\tx", 8))
	assert.Equal(t, "ab   x", expandTabsFromCol("ab\tx", 3))
	assert.Equal(t, "        ", expandTabsFromCol("\t", 8))
}
