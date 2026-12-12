package deployplan

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestActionTypeSafeString(t *testing.T) {
	assert.Equal(t, "create", Create.SafeString())
	assert.Equal(t, "*", Undefined.SafeString())
	// A saved plan is a file the user can edit, so an unknown action is not reported.
	assert.Equal(t, "*", ActionType("alice@example.com").SafeString())
}
