package teainput_test

import (
	"testing"

	"github.com/databricks/cli/libs/cmdio/teainput"
	"github.com/stretchr/testify/assert"
)

func TestPressRoundTrips(t *testing.T) {
	for _, name := range []string{
		"enter", "ctrl+c", "ctrl+j", "ctrl+h", "backspace", "alt+backspace",
		"esc", "tab", "shift+tab", "delete", "up", "down", "left", "right",
		"space", "alt+space", "q", "alt+f", "ctrl+n", "ctrl+p",
	} {
		ev, ok := teainput.Decode(teainput.Press(name))
		assert.True(t, ok)
		assert.Equal(t, name, ev.Key)
	}

	ev, _ := teainput.Decode(teainput.Type("abc"))
	assert.Equal(t, teainput.Event{Text: "abc"}, ev)
	ev, _ = teainput.Decode(teainput.Paste("x/y"))
	assert.Equal(t, teainput.Event{Text: "x/y", Paste: true}, ev)
}

func TestPressModifierOrderAndFunctionKeys(t *testing.T) {
	// Decode names chords in Bubble Tea's order, so both spellings of the same
	// chord decode to one name.
	for _, name := range []string{"alt+ctrl+h", "ctrl+alt+h"} {
		ev, ok := teainput.Decode(teainput.Press(name))
		assert.True(t, ok)
		assert.Equal(t, "ctrl+alt+h", ev.Key, name)
	}
	assert.Equal(t, teainput.Press("ctrl+alt+h"), teainput.Press("alt+ctrl+h"))

	ev, _ := teainput.Decode(teainput.Press("f1"))
	assert.Equal(t, teainput.Event{Key: "f1"}, ev)
	ev, _ = teainput.Decode(teainput.Press("f12"))
	assert.Equal(t, teainput.Event{Key: "f12"}, ev)
}

func TestPressPanicsOnUnknownName(t *testing.T) {
	assert.PanicsWithValue(t, `teainput.Press: unknown key "pageup"`, func() { teainput.Press("pageup") })
	assert.PanicsWithValue(t, `teainput.Press: unknown key "runes"`, func() { teainput.Press("runes") })
	assert.Panics(t, func() { teainput.Press("alt+runes") })
}
